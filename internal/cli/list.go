package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/archive"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/catalog"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/stats"
)

func newList() *cobra.Command {
	var project, harness, origin string
	var includeSuperseded bool
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List sessions, most recent first, with their key numbers",
		Long: `list parses every session transcript Claude Code has on disk and prints one line
per session: id, last activity, duration, turns, actions (API requests), tool
calls, output tokens, API-equivalent cost from ~/.sessionkit/pricing.json, and
the title.`,
		Example: "  skit list\n  skit list --project tools -n 5\n  skit list --json | jq '.[] | {id, title, requests}'",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			rep, err := catalog.Inspect()
			if err != nil {
				return err
			}
			a, err := archive.Open()
			if err != nil {
				return err
			}
			defer a.Close()
			rows, err := a.ListFiltered(rep, archive.ListOptions{
				Project:           project,
				Harness:           harness,
				Origin:            origin,
				IncludeSuperseded: includeSuperseded,
				UseIndex:          cacheWanted(cmd),
				Limit:             limit,
				Warn:              func(err error) { fmt.Fprintln(cmd.ErrOrStderr(), "skit:", err) },
			})
			if err != nil {
				return err
			}
			if jsonWanted(cmd) {
				return writeJSON(cmd.OutOrStdout(), rows)
			}
			w := cmd.OutOrStdout()
			fmt.Fprintf(w, "%-8s  %-16s %8s %5s %7s %5s %7s %7s  %s\n", "ID", "LAST ACTIVITY", "DURATION", "TURNS", "ACTIONS", "TOOLS", "OUT TOK", "API EQ", "TITLE")
			for _, r := range rows {
				title := truncate(r.Title, 50)
				if r.Recovered {
					title += "  [recovered]"
				}
				if r.ArchivedOnly {
					title += "  (archived; source gone)"
				}
				cost := r.CostUSD
				if cost == nil && len(r.UnknownCostModels) == 0 {
					cost = r.ClaudeCodeCostUSD
				}
				fmt.Fprintf(w, "%-8s  %-16s %8s %5d %7d %5d %7s %7s  %s\n", short(r.ID), localTime(r.LastAt), r.Duration, r.Turns+r.SystemTurns, r.Requests, r.ToolCalls,
					stats.FormatTokens(r.Usage.OutputTokens), money(cost), title)
			}
			if len(rows) == 0 {
				fmt.Fprintln(w, "no sessions found (see `skit doctor`)")
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&project, "project", "p", "", "only projects whose slug contains this text")
	cmd.Flags().StringVar(&harness, "harness", "", "only sessions from this harness: claude or antigravity")
	cmd.Flags().StringVar(&origin, "origin", "", "only sessions originating on this machine (e.g. mbp-1, air)")
	cmd.Flags().BoolVar(&includeSuperseded, "include-superseded", false, "include duplicate/subset teleport pulls superseded by a fuller copy")
	cmd.Flags().IntVarP(&limit, "limit", "n", 0, "stop after this many sessions (0 = all)")
	return cmd
}
