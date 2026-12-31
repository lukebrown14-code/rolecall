package screens

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/private"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

const updateChunk = 256 << 10

var (
	errUpdateDisk    = errors.New("Rolecall could not save the download on this computer. Check the free space and try again.")
	errUpdateChanged = errors.New("The downloaded update changed after it was checked. Rolecall stopped the installation.")
)

const (
	stageFolder       = "update-downloads-v1"
	stageRecord       = "active-download"
	stageRecordTemp   = "active-download.tmp"
	stagePrefix       = "rolecall-update-"
	stageRandomLength = 26
	maxStageRecord    = 128
	stageDirMode      = 0o700
	stageWindows      = "windows"
)

type updateStage struct {
	root  *os.Root
	lease *os.File
	// exposed is why others may read what is in it, or nil.
	exposed error
}

func openUpdateStage() (*updateStage, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil, errUpdateDisk
	}
	dir := filepath.Join(cache, "rolecall", stageFolder)
	exposed, err := makeStageDir(dir)
	if err != nil {
		return nil, errUpdateDisk
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || (runtime.GOOS != stageWindows && info.Mode().Perm()&0o077 != 0) {
		return nil, errUpdateDisk
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, errUpdateDisk
	}
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		_ = root.Close()
		return nil, errUpdateDisk
	}
	lease, err := store.HoldWorkspaceUpdateUse(dir, true)
	if err != nil {
		_ = root.Close()
		if errors.Is(err, store.ErrUpdateInUse) {
			return nil, errors.New("Another copy of Rolecall is preparing an update. Try again when it finishes.")
		}
		return nil, errUpdateDisk
	}
	current, err := os.Lstat(dir)
	if err != nil || !os.SameFile(current, opened) {
		_ = lease.Close()
		_ = root.Close()
		return nil, errUpdateDisk
	}
	s := &updateStage{root: root, lease: lease, exposed: exposed}
	lockInfo, err := lease.Stat()
	if err != nil {
		s.close()
		return nil, errUpdateDisk
	}
	// The lock belongs to the staging folder, not to a downloaded package.
	if lockInfo.Size() == 0 {
		if _, err := lease.WriteAt([]byte("Rolecall download staging lock\n"), 0); err != nil {
			s.close()
			return nil, errUpdateDisk
		}
	}
	if err := s.removePackage(); err != nil {
		s.close()
		return nil, errUpdateDisk
	}
	return s, nil
}

// makeStageDir makes the folder dir, private from the start, or makes one that is there private.
func makeStageDir(dir string) (exposed, err error) {
	if err := os.MkdirAll(filepath.Dir(dir), stageDirMode); err != nil {
		return nil, err
	}
	exposed, err = private.Mkdir(dir)
	if !errors.Is(err, os.ErrExist) {
		return exposed, err
	}
	if info, err := os.Lstat(dir); err != nil || info.Mode().Type() != os.ModeDir {
		return nil, errUpdateDisk // nothing that a link leads to is changed
	}
	if private.Windows != nil {
		_, exposed = private.Windows.Folder(dir)
	}
	return exposed, nil
}

// create makes a new file in the folder, private from the start.
func (s *updateStage) create(name string) (*os.File, error) {
	file, exposed, err := private.CreateFile(filepath.Join(s.root.Name(), name))
	if err != nil {
		return nil, err
	}
	s.exposed = cmp.Or(s.exposed, exposed)
	// It was made by its path, which must still lead to the folder that root holds.
	made, err := file.Stat()
	if held, rootErr := s.root.Lstat(name); err != nil || rootErr != nil || !os.SameFile(made, held) {
		_ = file.Close()
		return nil, errUpdateDisk
	}
	return file, nil
}

func (s *updateStage) close() {
	_ = s.removePackage()
	_ = s.root.Close()
	_ = s.lease.Close()
}

func (s *updateStage) removePackage() error {
	// A process can die before it publishes a record or after writing part of
	// the package. Only the exact recorded regular file belongs to Rolecall.
	if err := s.removeRegular(stageRecordTemp); err != nil {
		return err
	}
	info, err := s.root.Lstat(stageRecord)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxStageRecord {
		return errUpdateDisk
	}
	record, err := s.root.Open(stageRecord)
	if err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(record, maxStageRecord+1))
	if err = errors.Join(err, record.Close()); err != nil {
		return err
	}
	if len(data) > maxStageRecord {
		return errUpdateDisk
	}
	name, newline := strings.CutSuffix(string(data), "\n")
	suffix, prefixed := strings.CutPrefix(name, stagePrefix)
	if !newline || !prefixed || len(suffix) < stageRandomLength || strings.ContainsFunc(suffix, func(r rune) bool {
		return !strings.ContainsRune("ABCDEFGHIJKLMNOPQRSTUVWXYZ234567", r)
	}) {
		return errUpdateDisk
	}
	if err := s.removeRegular(name); err != nil {
		return err
	}
	return s.root.Remove(stageRecord)
}

func (s *updateStage) removeRegular(name string) error {
	info, err := s.root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return errUpdateDisk
	}
	if err := s.root.Remove(name); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (s *updateStage) createPackage() (*os.File, error) {
	name := stagePrefix + rand.Text()
	record, err := s.create(stageRecordTemp)
	if err != nil {
		return nil, err
	}
	_, err = record.WriteString(name + "\n")
	if err := errors.Join(err, record.Sync(), record.Close()); err != nil {
		return nil, err
	}
	if err := s.root.Rename(stageRecordTemp, stageRecord); err != nil {
		return nil, err
	}
	file, err := s.create(name)
	if err != nil {
		return nil, errors.Join(err, s.root.Remove(stageRecord))
	}
	return file, nil
}

func (s *updateStage) download(ctx context.Context, client *updateDownloads, asset releaseAsset) (*os.File, error) {
	body, err := client.open(ctx, asset)
	if errors.Is(err, errReleaseFileMissing) {
		return nil, errUpdateDownload
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	file, err := s.createPackage()
	if err != nil {
		return nil, errUpdateDisk
	}
	keep := false
	defer func() {
		if !keep {
			_ = file.Close()
		}
	}()
	buf := make([]byte, updateChunk)
	var downloaded int64
	for downloaded < asset.Size {
		part := buf[:min(int64(len(buf)), asset.Size-downloaded)]
		if _, err := io.ReadFull(body, part); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return nil, errUpdateSize
			}
			return nil, errUpdateDownload
		}
		if _, err := file.Write(part); err != nil {
			return nil, errUpdateDisk
		}
		downloaded += int64(len(part))
	}
	if extra, err := io.ReadFull(body, buf[:1]); extra != 0 {
		return nil, errUpdateSize
	} else if err != io.EOF {
		return nil, errUpdateDownload
	}
	if err := file.Sync(); err != nil {
		return nil, errUpdateDisk
	}
	keep = true
	return file, nil
}

type stagedUpdate struct {
	ctx     context.Context
	file    *os.File
	size    int64
	offset  int64
	hashes  [][sha256.Size]byte
	buffer  []byte
	pending []byte
	failure error
}

func verifyStagedUpdate(ctx context.Context, file *os.File, size int64, sum [sha256.Size]byte) (*stagedUpdate, error) {
	u := &stagedUpdate{
		ctx: ctx, file: file, size: size, buffer: make([]byte, updateChunk),
		hashes: make([][sha256.Size]byte, 0, (size+updateChunk-1)/updateChunk),
	}
	full := sha256.New()
	for offset := int64(0); offset < size; {
		if ctx.Err() != nil {
			return nil, errUpdateStopped
		}
		part := u.buffer[:min(int64(updateChunk), size-offset)]
		if _, err := file.ReadAt(part, offset); err != nil {
			return nil, errUpdateProof
		}
		_, _ = full.Write(part)
		u.hashes = append(u.hashes, sha256.Sum256(part))
		offset += int64(len(part))
	}
	if _, err := file.ReadAt(u.buffer[:1], size); err != io.EOF || [sha256.Size]byte(full.Sum(nil)) != sum {
		return nil, errUpdateProof
	}
	return u, nil
}

// Read checks each chunk on the original handle and returns only the checked bytes from
// its private buffer. Replacing the path cannot redirect the handle. Overwriting the
// open file cannot change a chunk between its hash and delivery.
func (u *stagedUpdate) Read(p []byte) (int, error) {
	switch {
	case u.failure != nil:
		return 0, u.failure
	case u.ctx.Err() != nil:
		u.failure = errUpdateStopped
		return 0, u.failure
	case len(p) == 0:
		return 0, nil
	case u.complete():
		return 0, io.EOF
	}
	if len(u.pending) == 0 {
		part := u.buffer[:min(int64(updateChunk), u.size-u.offset)]
		if _, err := u.file.ReadAt(part, u.offset); err != nil || sha256.Sum256(part) != u.hashes[u.offset/updateChunk] {
			u.failure = errUpdateChanged
			return 0, u.failure
		}
		u.offset += int64(len(part))
		if u.offset == u.size {
			var extra [1]byte
			if _, err := u.file.ReadAt(extra[:], u.size); err != io.EOF {
				u.failure = errUpdateChanged
				return 0, u.failure
			}
		}
		u.pending = part
	}
	n := copy(p, u.pending)
	u.pending = u.pending[n:]
	return n, nil
}

func (u *stagedUpdate) complete() bool {
	return u.offset == u.size && len(u.pending) == 0
}
