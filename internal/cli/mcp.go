package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/archive"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/catalog"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/mcp"
)

func newMCP() *cobra.Command {
	return &cobra.Command{
		Use:   "mcp",
		Short: "Run the SessionKit MCP server and interactive MCP App over stdio",
		Long: `mcp speaks JSON-RPC 2.0 Model Context Protocol over stdin and stdout, serving
SessionKit tools (open_skit, search_sessions, session_summary, list_artifacts)
and the single-file interactive MCP App resource (ui://skit/app.html, MIME
text/html;profile=mcp-app) with side-pane and sidebar entrypoints for
Antigravity.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := archive.Open()
			if err != nil {
				return err
			}
			defer a.Close()
			a.EnableCache(archive.DefaultCacheBytes)

			emb := newEmbedder(a.Home, false)
			emb.IdleStop = 10 * time.Minute
			defer emb.Close()

			srv := &mcp.Server{
				Version:  cmd.Root().Version,
				Archive:  a,
				Inspect:  catalog.Inspect,
				Embedder: emb,
				Logf: func(format string, args ...any) {
					fmt.Fprintf(os.Stderr, "skit mcp: "+format+"\n", args...)
				},
			}

			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return srv.Serve(ctx, os.Stdin, os.Stdout)
		},
	}
}
