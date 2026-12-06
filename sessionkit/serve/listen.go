package serve

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// maxSocketPath is the longest Unix socket path the kernel accepts (sun_path
// is 104 bytes on macOS, 108 on Linux; the NUL terminator takes one).
const maxSocketPath = 103

// Listen binds the Unix socket. A stale socket file from a crashed server is
// replaced; a live one is an error, so a second skit never starts watching or
// archiving beside the first.
func Listen(socket string) (net.Listener, error) {
	if len(socket) > maxSocketPath {
		return nil, fmt.Errorf("socket path is %d bytes; Unix sockets allow at most %d on this platform. Use a shorter --socket path", len(socket), maxSocketPath)
	}
	if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
		return nil, err
	}
	if _, err := os.Stat(socket); err == nil {
		if conn, err := net.DialTimeout("unix", socket, 200*time.Millisecond); err == nil {
			conn.Close()
			return nil, fmt.Errorf("another skit is already serving on %s", socket)
		}
		os.Remove(socket)
	}
	ln, err := net.Listen("unix", socket)
	if err != nil {
		return nil, err
	}
	os.Chmod(socket, 0o600)
	return ln, nil
}

// ListenAndServe is Listen followed by Serve.
func (s *Server) ListenAndServe(ctx context.Context, socket string) error {
	ln, err := Listen(socket)
	if err != nil {
		return err
	}
	return s.Serve(ctx, ln, socket)
}

// Serve answers requests on ln until ctx is done, then removes the socket file.
func (s *Server) Serve(ctx context.Context, ln net.Listener, socket string) error {
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	go s.trimCacheEvery(ctx)
	select {
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := srv.Shutdown(shutdown)
		os.Remove(socket)
		return err
	case err := <-errc:
		os.Remove(socket)
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
