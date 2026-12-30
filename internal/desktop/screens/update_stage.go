package screens

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
)

const updateChunk = 256 << 10

var (
	errUpdateDisk    = errors.New("Rolecall could not save the download on this computer. Check the free space and try again.")
	errUpdateChanged = errors.New("The downloaded update changed after it was checked. Rolecall stopped the installation.")
)

func downloadUpdate(ctx context.Context, client *updateDownloads, asset releaseAsset) (*os.File, error) {
	body, err := client.open(ctx, asset)
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	// No pathname is saved or reopened. A crash can leave this temporary file, but no
	// later run looks for it. Every attempt downloads afresh into an exclusive file.
	file, err := os.CreateTemp("", "rolecall-update-*")
	if err != nil {
		return nil, errUpdateDisk
	}
	keep := false
	defer func() {
		if !keep {
			_ = file.Close()
			_ = os.Remove(file.Name())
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
