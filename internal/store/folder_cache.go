package store

import (
	"bytes"
	"crypto/sha256"
	"os"
	"sync"
	"time"
)

// fileCacheSettle is how old a file's mtime must be before its cached digest or parsed
// gaps are trusted. A file modified within this window could be rewritten in place inside
// the same filesystem timestamp tick, so it is read afresh (racy-git guard).
const fileCacheSettle = 50 * time.Millisecond

type cachedFile struct {
	info      os.FileInfo
	hasText   bool
	digest    [sha256.Size]byte
	gaps      []string
	gapsKnown bool
}

// fileCache holds per-file stat-validated digests and parsed fit.md gaps for one Store,
// so repeated Scans and Stats renders do not re-read and re-hash unchanged files.
type fileCache struct {
	mu    sync.RWMutex
	files map[string]cachedFile
}

func newFileCache() *fileCache {
	return &fileCache{files: map[string]cachedFile{}}
}

func fileMatches(cached, now os.FileInfo) bool {
	if cached == nil || now == nil {
		return false
	}
	return os.SameFile(cached, now) &&
		cached.Size() == now.Size() &&
		cached.ModTime().Equal(now.ModTime()) &&
		time.Since(now.ModTime()) >= fileCacheSettle
}

// docInfo returns whether path holds non-whitespace text and its SHA-256 digest, reading
// the file only when the stat-validated cache misses. info must come from os.Lstat (or
// DirEntry.Info on a regular file).
func (s *Store) docInfo(path string, info os.FileInfo) (hasText bool, digest [sha256.Size]byte, err error) {
	if s.cache != nil {
		s.cache.mu.RLock()
		entry, ok := s.cache.files[path]
		s.cache.mu.RUnlock()
		if ok && fileMatches(entry.info, info) {
			return entry.hasText, entry.digest, nil
		}
	}
	b, err := orAfterTrade(path, os.ReadFile)
	if err != nil {
		return false, digest, err
	}
	hasText = len(bytes.TrimSpace(b)) != 0
	digest = sha256.Sum256(b)
	if s.cache != nil {
		s.cache.mu.Lock()
		prev := s.cache.files[path]
		prev.info = pinned(info)
		prev.hasText = hasText
		prev.digest = digest
		prev.gaps = nil
		prev.gapsKnown = false
		s.cache.files[path] = prev
		s.cache.mu.Unlock()
	}
	return hasText, digest, nil
}

// cachedFitGaps reads and parses a fit.md file's gaps, reusing the parsed list when the
// file's stat metadata has not changed.
func (s *Store) cachedFitGaps(path string) ([]string, error) {
	info, err := orAfterTrade(path, os.Lstat)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, &os.PathError{Op: opRead, Path: path, Err: os.ErrInvalid}
	}
	if s.cache != nil {
		s.cache.mu.RLock()
		entry, ok := s.cache.files[path]
		s.cache.mu.RUnlock()
		if ok && entry.gapsKnown && fileMatches(entry.info, info) {
			return entry.gaps, nil
		}
	}
	b, err := orAfterTrade(path, os.ReadFile)
	if err != nil {
		return nil, err
	}
	gaps := FitGaps(DocumentText(string(b)))
	if s.cache != nil {
		s.cache.mu.Lock()
		entry := s.cache.files[path]
		entry.info = pinned(info)
		entry.gaps = gaps
		entry.gapsKnown = true
		s.cache.files[path] = entry
		s.cache.mu.Unlock()
	}
	return gaps, nil
}
