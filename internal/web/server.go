// Package web is the Desktop app: server-rendered pages behind one http.Handler, served
// on this machine only (ADR-0012). It reads and writes the Workspace through
// internal/store, never directly.
package web

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// loopback is the only address the Desktop app binds, with a port the system picks.
const loopback = "127.0.0.1:0"

// Limits on one connection, so a stuck or hostile client cannot hold the server. A
// handler that needs longer sets its own deadline with http.ResponseController.
const (
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 30 * time.Second
	writeTimeout      = 60 * time.Second
	idleTimeout       = 2 * time.Minute
	shutdownTimeout   = 3 * time.Second
	maxHeaderBytes    = 16 << 10
)

// Server is one run of the Desktop app. Its port, token and session last for that run.
type Server struct {
	listener net.Listener
	gate     *gate
	handler  http.Handler
}

// Listen binds a random port on 127.0.0.1 for the Workspace. Serve starts answering.
func Listen(workspace *store.Store) (*Server, error) {
	listener, err := net.Listen("tcp4", loopback)
	if err != nil {
		return nil, fmt.Errorf("listen on 127.0.0.1: %w", err)
	}
	g := newGate(listener.Addr().String())
	a := &app{workspace: workspace, postToken: g.postToken}
	return &Server{listener: listener, gate: g, handler: g.protect(a.routes())}, nil
}

// Handler is the whole Desktop app, with every check in security.go in front of it.
func (s *Server) Handler() http.Handler { return s.handler }

// URL is the link to print. It works until the server stops, so it is a secret: anyone
// on this machine who has it can open the Workspace.
func (s *Server) URL() string { return s.link(s.gate.token) }

// BrowserURL is a link to pass to the program that opens the browser. Other users of the
// machine can read a program's arguments, so this link has a token of its own that works
// once; asking for another one replaces it.
func (s *Server) BrowserURL() string { return s.link(s.gate.newBrowserToken()) }

func (s *Server) link(token string) string {
	u := url.URL{Scheme: "http", Host: s.gate.host, Path: "/", RawQuery: url.Values{tokenParam: {token}}.Encode()}
	return u.String()
}

// Serve answers requests until ctx ends, then lets requests in progress finish for a
// short time and closes every connection.
func (s *Server) Serve(ctx context.Context) error {
	server := &http.Server{
		Handler:           s.handler,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
	}
	failed := make(chan error, 1)
	go func() { failed <- server.Serve(s.listener) }()
	select {
	case err := <-failed:
		return fmt.Errorf("serve the Desktop app: %w", err)
	case <-ctx.Done():
	}
	// ctx has already ended, so the grace period needs a context of its own.
	grace, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	err := server.Shutdown(grace)
	if errors.Is(err, context.DeadlineExceeded) {
		// A browser often holds a spare connection open; that is not a failure to stop.
		return server.Close()
	}
	return err
}
