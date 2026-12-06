package cli

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/archive"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/catalog"
)

func newForget() *cobra.Command {
	var yes, undo bool
	cmd := &cobra.Command{
		Use:   "forget <session>",
		Short: "Delete one session from the archive and index, and remember not to re-ingest it",
		Long: `forget removes a single session from everything skit keeps under ~/.sessionkit:
its compressed transcript and companion files in archive/ (including any
.prev-<time> copies), its rows in skit.sqlite (segments, FTS5 postings, chunks,
files, primitive uses, artifacts), any vectors no remaining session uses, and
its entry in annotations.json. Freed SQLite pages and WAL frames are scrubbed
with an FTS rebuild, VACUUM and WAL truncation.

The source transcript in ~/.claude or ~/.gemini/antigravity is NEVER modified
or deleted. Because the source may still be on disk, forget also records the
session ID in ~/.sessionkit/forgotten.json so background sweeps, the watcher,
list, show, overview and now ignore it. Pass --undo (or 'skit archive --unforget <id>')
to clear that tombstone.

Destructive by intent: forget prints what it will remove and asks for
confirmation unless --yes is given. Non-interactive runs and --json require --yes.`,
		Example: "  skit forget 36086585\n  skit forget 36086585 --yes\n  skit forget 36086585 --undo",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rep, err := catalog.Inspect()
			if err != nil {
				return err
			}
			a, err := archive.Open()
			if err != nil {
				return err
			}
			defer a.Close()

			plan, err := a.PlanForget(rep, args[0])
			if err != nil {
				return err
			}

			if undo {
				if err := a.Unforget(plan.ID); err != nil {
					return err
				}
				if jsonWanted(cmd) {
					return writeJSON(cmd.OutOrStdout(), map[string]any{"id": plan.ID, "forgotten": false})
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Cleared forgotten tombstone for %s. Run 'skit archive %s' to archive it again.\n", plan.ID, short(plan.ID))
				return nil
			}

			w := cmd.OutOrStdout()
			if !yes {
				if jsonWanted(cmd) {
					return fmt.Errorf("refusing to delete %s without --yes", plan.ID)
				}
				if !isTerminal(os.Stdin) {
					return fmt.Errorf("refusing to delete %s without --yes (stdin is not a terminal)", plan.ID)
				}
				title := plan.Title
				if title == "" {
					title = "(untitled)"
				}
				fmt.Fprintf(w, "Session  %s  %s\n", plan.ID, title)
				if plan.Project != "" {
					fmt.Fprintf(w, "Project  %s (%s)\n", plan.Project, plan.Harness)
				}
				fmt.Fprintf(w, "Archive  %d file(s), %s under %s/archive\n", len(plan.ArchiveFiles), humanBytes(plan.ArchiveBytes), a.Home)
				fmt.Fprintf(w, "Index    indexed=%v · annotated=%v\n", plan.Indexed, plan.Annotated)
				if plan.SourceExists {
					fmt.Fprintf(w, "Source   %s (kept untouched; ID added to forgotten.json so sweeps ignore it)\n", plan.SourcePath)
				}
				fmt.Fprintf(w, "\nDelete this session from the archive and index? Type 'yes' to confirm: ")
				line, _ := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
				if strings.TrimSpace(line) != "yes" {
					return fmt.Errorf("aborted")
				}
			}

			res, err := a.Forget(rep, plan.ID)
			if err != nil {
				return err
			}
			if jsonWanted(cmd) {
				return writeJSON(w, res)
			}
			fmt.Fprintf(w, "Forgot %s: removed %d archive file(s) (%s), index=%v, pruned %d vector(s), annotations=%v.\n",
				res.ID, res.RemovedFiles, humanBytes(res.RemovedBytes), res.RemovedIndex, res.PrunedVectors, res.RemovedAnnotation)
			if res.SourceExists {
				fmt.Fprintf(w, "Note: source transcript in %s is untouched; %s is recorded in forgotten.json so skit ignores it.\n", res.Harness, short(res.ID))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "delete without interactive confirmation")
	cmd.Flags().BoolVar(&undo, "undo", false, "clear the forgotten.json tombstone for this session without deleting anything")
	return cmd
}

func isTerminal(f *os.File) bool {
	if f == nil {
		return false
	}
	st, err := f.Stat()
	return err == nil && (st.Mode()&os.ModeCharDevice) != 0
}
