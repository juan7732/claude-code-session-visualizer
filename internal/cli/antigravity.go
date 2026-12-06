package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/antigravity"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/catalog"
)

func newAntigravity() *cobra.Command {
	var roots []string
	cmd := &cobra.Command{
		Use:   "antigravity",
		Short: "How Antigravity is configured on this Mac: daemons, plugins, MCP servers, projects, skills, and GEMINI.md files (redacted)",
		Long: `antigravity inspects ~/.gemini/antigravity and ~/.gemini/config strictly read-only:
running language-server daemons, redacted user settings, installed plugins, MCP
servers, projects, skills, and GEMINI.md / AGENTS.md instruction files (metadata
only — never file contents or credentials).`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			rep, err := catalog.Inspect()
			if err != nil {
				return err
			}
			snap, err := antigravity.ReadConfig(rep.AntigravityDir, rep.GeminiConfigDir, roots)
			if err != nil {
				return err
			}
			if jsonWanted(cmd) {
				return writeJSON(cmd.OutOrStdout(), snap)
			}
			w := cmd.OutOrStdout()
			fmt.Fprintf(w, "Antigravity    %s\nConfig         %s\nConversations  %d\n", snap.AppDataDir, snap.ConfigDir, snap.Conversations)
			fmt.Fprintf(w, "\nDaemons (%d)\n", len(snap.Daemons))
			for _, d := range snap.Daemons {
				state := "stopped"
				if d.Alive {
					state = "running"
				}
				fmt.Fprintf(w, "  pid %-7d %-8s http :%-6d ls %s\n", d.PID, state, d.HTTPPort, d.LSVersion)
			}
			fmt.Fprintf(w, "\nPlugins (%d)\n", len(snap.Plugins))
			for _, p := range snap.Plugins {
				state := "enabled"
				if p.Disabled {
					state = "disabled"
				}
				fmt.Fprintf(w, "  %-24s %-9s %d skills · %d agents · %d mcp\n", p.Name, state, len(p.Skills), len(p.Agents), len(p.MCPServers))
			}
			fmt.Fprintf(w, "\nMCP servers (%d)\n", len(snap.MCPServers))
			for _, m := range snap.MCPServers {
				target := m.Program
				if m.URL != "" {
					target = m.URL
				}
				fmt.Fprintf(w, "  %-24s %-16s %-6s %s\n", m.Name, m.Scope, m.Transport, target)
			}
			fmt.Fprintf(w, "\nProjects (%d)\n", len(snap.Projects))
			for _, p := range snap.Projects {
				fmt.Fprintf(w, "  %-24s %s\n", p.Name, strings.Join(p.Folders, ", "))
			}
			fmt.Fprintf(w, "\nInstructions (%d) · Skills (%d)\n", len(snap.Instructions), len(snap.Skills))
			return nil
		},
	}
	cmd.Flags().StringSliceVar(&roots, "root", nil, "additional workspace directories to check for GEMINI.md / AGENTS.md / skills")
	return cmd
}
