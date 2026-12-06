// Command skitd runs the self-hosted SessionKit vault daemon (ADR 0013):
// receives incremental session bundles from personal Macs over `/sync/v0/*`
// and serves the token-protected read-only web UI at `/`.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/archive"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/home"
	skitsync "github.com/juan7732/claude-code-session-visualizer/sessionkit/sync"
)

var version = "dev"

func main() {
	var listen, dataDir, device, tokenFile string
	var showVersion bool
	flag.StringVar(&listen, "listen", "0.0.0.0:8480", "TCP address to listen on")
	flag.StringVar(&dataDir, "home", "", "vault storage directory (defaults to $SKIT_HOME or ~/.sessionkit)")
	flag.StringVar(&device, "device", "", "vault host label (defaults to hostname)")
	flag.StringVar(&tokenFile, "token-file", "", "file containing the Bearer token (alternative to $SKITD_TOKEN)")
	flag.BoolVar(&showVersion, "version", false, "print version and exit")
	flag.Parse()

	if showVersion {
		fmt.Printf("skitd version %s\n", version)
		return
	}

	token := strings.TrimSpace(os.Getenv("SKITD_TOKEN"))
	if token == "" && tokenFile != "" {
		b, err := os.ReadFile(tokenFile)
		if err != nil {
			log.Fatalf("skitd: reading token file: %v", err)
		}
		token = strings.TrimSpace(string(b))
	}
	if len(token) < 16 {
		log.Fatalf("skitd: SKITD_TOKEN (or --token-file) must be set to a random secret of at least 16 characters")
	}

	if dataDir == "" {
		var err error
		dataDir, err = home.Dir()
		if err != nil {
			log.Fatalf("skitd: %v", err)
		}
	}
	arch, err := archive.OpenAt(dataDir)
	if err != nil {
		log.Fatalf("skitd: opening archive at %s: %v", dataDir, err)
	}
	defer arch.Close()
	arch.EnableCache(128 << 20)

	if device == "" {
		device = home.LocalHost(dataDir)
	}
	vault := &skitsync.VaultServer{
		Archive: arch,
		Token:   token,
		Version: version,
		Device:  device,
		Logf:    log.Printf,
	}

	srv := &http.Server{
		Addr:              listen,
		Handler:           vault.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       5 * time.Minute,
		WriteTimeout:      5 * time.Minute,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	log.Printf("skitd %s (%s) serving vault %s on %s", version, device, dataDir, listen)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("skitd: %v", err)
	}
}
