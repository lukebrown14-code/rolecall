package store

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

const lastClientFile = ".rolecall-last-client.json"
const clientNameLimit = 120

// ClientConnection is the name and time of the most recent MCP connection.
type ClientConnection struct {
	Name string    `json:"name"`
	At   time.Time `json:"at"`
}

// RecordClientConnection replaces this Workspace's last connection as a single file.
func (s *Store) RecordClientConnection(ctx context.Context, name string) error {
	name = clientName(name)
	return s.Exclusively(ctx, func(s *Store) error {
		connection := ClientConnection{Name: name, At: time.Now().UTC()}
		data, err := json.Marshal(connection)
		if err != nil {
			return err
		}
		return s.atomicWrite(filepath.Join(s.root, lastClientFile), data, privateFileMode)
	})
}

// LastClientConnection reads the last connection, if a usable record exists.
func (s *Store) LastClientConnection() (ClientConnection, bool) {
	var connection ClientConnection
	path := filepath.Join(s.root, lastClientFile)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return connection, false
	}
	data, err := readRegular(path)
	if err != nil || json.Unmarshal(data, &connection) != nil || connection.At.IsZero() {
		return ClientConnection{}, false
	}
	connection.Name = clientName(connection.Name)
	return connection, true
}

func clientName(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, name)
	runes := []rune(strings.TrimSpace(name))
	switch {
	case len(runes) == 0:
		return "Unknown client"
	case len(runes) > clientNameLimit:
		return string(runes[:clientNameLimit]) + "…"
	default:
		return string(runes)
	}
}
