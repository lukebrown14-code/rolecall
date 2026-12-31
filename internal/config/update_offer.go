package config

import (
	"io"
	"os"
	"path/filepath"
)

// ReadUpdateOffer reads the last published release response saved beside Settings.
func ReadUpdateOffer(settings string, limit int64) ([]byte, error) {
	f, err := os.Open(filepath.Join(filepath.Dir(settings), "update-offer.json"))
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, limit))
}

// SaveUpdateOffer replaces the cached response atomically.
func SaveUpdateOffer(settings string, data []byte) error {
	// Why others may read it is left out: it is public release data.
	_, err := write(filepath.Join(filepath.Dir(settings), "update-offer.json"), string(data))
	return err
}
