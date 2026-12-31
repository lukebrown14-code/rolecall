package store

// The ads fetch_ad read, kept a short while so capture_lead can save one without the
// client retyping it, and without fetching anything itself. They are a cache, not records:
// on disk so a server restarted between the two calls still has them, few, and short-lived.

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"
)

const (
	// FetchedAdsDir is the cache's folder in the Workspace.
	FetchedAdsDir = ".rolecall-fetched"
	// FetchedAdLife is how long a kept ad can be saved.
	FetchedAdLife = time.Hour
	// MaxFetchedAd is the largest kept ad, and fetchedAdsKept how many are kept at once.
	MaxFetchedAd   = 2 * MaxTextSize
	fetchedAdsKept = 20
	// A reference is fetchedRandomBytes and then a digest of them and the ad, fetchedRefBytes in all.
	fetchedRefBytes    = 16
	fetchedRandomBytes = 8
	fetchedIgnore      = "*\n"
)

// ErrNoFetchedAd is a reference to no ad kept: unknown, expired or pushed out.
var ErrNoFetchedAd = errors.New("no fetched ad by that reference")

// SaveFetchedAd keeps data and returns the reference FetchedAd reads it by. It drops the
// expired ads, then the oldest past the number kept.
func (s *Store) SaveFetchedAd(data []byte) (string, error) {
	if len(data) > MaxFetchedAd {
		return "", errors.New("the ad is too large to keep")
	}
	random := make([]byte, fetchedRandomBytes)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	ref := fetchedRef(random, data)
	return writing(s, func(s *Store) (string, error) {
		dir := filepath.Join(s.root, FetchedAdsDir)
		if err := s.fs().MkdirAll(dir, privateDirMode); err != nil {
			return "", err
		}
		if err := plainDir(dir); err != nil {
			return "", err
		}
		// The folder ignores itself, so a Workspace kept in Git never stages an ad or its
		// address, whatever its own .gitignore says. One that is there may be the Owner's.
		ignore := filepath.Join(dir, gitignoreFile)
		if there, err := lexists(ignore); err != nil {
			return "", err
		} else if !there {
			if err := s.atomicWrite(ignore, []byte(fetchedIgnore), privateFileMode); err != nil {
				return "", err
			}
		}
		if err := s.pruneFetchedAds(dir); err != nil {
			return "", err
		}
		return ref, s.atomicWrite(filepath.Join(dir, ref), data, privateFileMode)
	})
}

// fetchedRef is the reference of data. It holds a digest of the ad, so a file shows by itself
// that Rolecall wrote it and that nobody has changed it since.
func fetchedRef(random, data []byte) string {
	sum := sha256.Sum256(slices.Concat(random, data))
	return hex.EncodeToString(slices.Concat(random, sum[:fetchedRefBytes-fetchedRandomBytes]))
}

// isFetchedRef reports a name of the shape SaveFetchedAd gives, which is lowercase.
func isFetchedRef(name string) bool {
	raw, err := hex.DecodeString(name)
	return err == nil && len(raw) == fetchedRefBytes && hex.EncodeToString(raw) == name
}

// wroteFetchedAd reports that the file at path is an ad just as SaveFetchedAd wrote it.
func wroteFetchedAd(path string, size int64) bool {
	name := filepath.Base(path)
	if !isFetchedRef(name) || size > MaxFetchedAd {
		return false
	}
	random, err := hex.DecodeString(name[:hex.EncodedLen(fetchedRandomBytes)])
	if err != nil {
		return false
	}
	data, err := readRegular(path)
	return err == nil && fetchedRef(random, data) == name
}

// pruneFetchedAds leaves room in dir for one more. Any file that does not show that Rolecall wrote
// it stays: the Owner's, an ad edited since, or one from before references held a digest.
func (s *Store) pruneFetchedAds(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var kept []fs.FileInfo
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || !wroteFetchedAd(filepath.Join(dir, info.Name()), info.Size()) {
			continue
		}
		kept = append(kept, info)
	}
	slices.SortFunc(kept, func(a, b fs.FileInfo) int { return b.ModTime().Compare(a.ModTime()) })
	for i, info := range kept {
		if i < fetchedAdsKept-1 && time.Since(info.ModTime()) < FetchedAdLife {
			continue
		}
		if err := s.fs().Remove(filepath.Join(dir, info.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// FetchedAd is the ad kept under ref, or ErrNoFetchedAd. ref comes from a client, so only
// the shape SaveFetchedAd gives is looked for.
func (s *Store) FetchedAd(ref string) ([]byte, error) {
	if !isFetchedRef(ref) {
		return nil, ErrNoFetchedAd
	}
	dir := filepath.Join(s.root, FetchedAdsDir)
	if err := plainDir(dir); errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNoFetchedAd
	} else if err != nil {
		return nil, err
	}
	// Opened without following a link, then checked and read through the one handle.
	f, err := os.OpenFile(filepath.Join(dir, ref), os.O_RDONLY|openOwn, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNoFetchedAd
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	switch {
	case err != nil:
		return nil, err
	case !info.Mode().IsRegular() || time.Since(info.ModTime()) >= FetchedAdLife:
		return nil, ErrNoFetchedAd
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxFetchedAd+1))
	if err == nil && len(data) > MaxFetchedAd {
		return nil, ErrNoFetchedAd
	}
	return data, err
}

// plainDir refuses a path that is not a folder of its own, a symlink above all.
func plainDir(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return &os.PathError{Op: "lstat", Path: path, Err: errors.New("not a folder")}
	}
	return nil
}
