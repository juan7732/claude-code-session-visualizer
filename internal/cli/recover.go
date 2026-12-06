package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/archive"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/catalog"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/transcript"
)

var remoteSessionTokenRe = regexp.MustCompile(`(?:session_[A-Za-z0-9_-]+|[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})`)

type recoverCheckReport struct {
	Checked int      `json:"checked"`
	Present []string `json:"present"`
	Missing []string `json:"missing"`
	Note    string   `json:"note,omitempty"`
}

type recoverPullItem struct {
	Requested string `json:"requested"`
	ID        string `json:"id,omitempty"`
	Project   string `json:"project,omitempty"`
	Origin    string `json:"origin_host,omitempty"`
	Action    string `json:"action"` // recovered | already_present | failed
	Records   int    `json:"records,omitempty"`
	Error     string `json:"error,omitempty"`
}

func newRecover() *cobra.Command {
	var checkOnly bool
	var fromList, claudeBin string
	cmd := &cobra.Command{
		Use:   "recover [session-id-or-url...]",
		Short: "Check or pull missing cloud/Remote Control sessions via 'claude --teleport' (#15)",
		Long: `recover checks which claude.ai / Remote Control sessions are missing from your
local archive (--check) or pulls missing ones into ~/.sessionkit without
resuming work or touching your active git working tree.

skit never reads or handles Anthropic account credentials itself: pulls run
'claude --teleport <id>' inside an isolated temporary git directory with stdin
closed so Claude Code materialises the transcript and exits immediately, after
which skit archives the transcript, infers its original workspace and machine,
and deduplicates repeated pulls.`,
		Example: "  skit recover --check session_01AbCdEf...\n  skit recover --check --from-list sessions.txt\n  skit recover session_01AbCdEf...",
		RunE: func(cmd *cobra.Command, args []string) error {
			ids, err := collectRecoveryIDs(args, fromList)
			if err != nil {
				return err
			}
			if len(ids) == 0 {
				return errors.New("pass one or more session IDs / claude.ai/code URLs, or --from-list <file>")
			}
			rep, err := catalog.Inspect()
			if err != nil {
				return err
			}
			a, err := archive.Open()
			if err != nil {
				return err
			}
			defer a.Close()

			known := knownRecoverySet(a, rep)
			var present, missing []string
			for _, id := range ids {
				if known[strings.ToLower(id)] {
					present = append(present, id)
				} else {
					missing = append(missing, id)
				}
			}
			if present == nil {
				present = []string{}
			}
			if missing == nil {
				missing = []string{}
			}

			if checkOnly {
				out := recoverCheckReport{
					Checked: len(ids),
					Present: present,
					Missing: missing,
				}
				if jsonWanted(cmd) {
					return writeJSON(cmd.OutOrStdout(), out)
				}
				fmt.Fprintf(cmd.OutOrStdout(), "checked %d session(s): %d already archived, %d missing locally\n",
					out.Checked, len(out.Present), len(out.Missing))
				for _, m := range out.Missing {
					fmt.Fprintf(cmd.OutOrStdout(), "  missing  %s\n", m)
				}
				return nil
			}

			bin := claudeBin
			if bin == "" {
				bin, err = exec.LookPath("claude")
				if err != nil {
					return errors.New("'claude' CLI not found on PATH (pass --claude-bin)")
				}
			}

			var results []recoverPullItem
			failed := 0
			for _, id := range ids {
				if known[strings.ToLower(id)] {
					results = append(results, recoverPullItem{Requested: id, ID: id, Action: "already_present"})
					continue
				}
				item := pullTeleportSession(bin, id, a)
				if item.Action == "failed" {
					failed++
				}
				results = append(results, item)
				if !jsonWanted(cmd) {
					if item.Error != "" {
						fmt.Fprintf(cmd.OutOrStdout(), "  failed    %s: %s\n", id, item.Error)
					} else {
						fmt.Fprintf(cmd.OutOrStdout(), "  recovered %s → %s (%s · %d records)\n",
							id, short(item.ID), item.Project, item.Records)
					}
				}
			}
			if jsonWanted(cmd) {
				return writeJSON(cmd.OutOrStdout(), results)
			}
			if failed > 0 {
				return fmt.Errorf("%d of %d session recoveries failed", failed, len(ids))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&checkOnly, "check", false, "only report which of the given sessions are missing from the archive")
	cmd.Flags().StringVar(&fromList, "from-list", "", "file containing session IDs or claude.ai/code/sessions URLs (one or more per line)")
	cmd.Flags().StringVar(&claudeBin, "claude-bin", "", "path to the claude binary (defaults to 'claude' on PATH)")
	return cmd
}

func collectRecoveryIDs(args []string, listFile string) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	addFrom := func(text string) {
		for _, tok := range remoteSessionTokenRe.FindAllString(text, -1) {
			key := strings.ToLower(tok)
			if !seen[key] {
				seen[key] = true
				out = append(out, tok)
			}
		}
	}
	for _, a := range args {
		addFrom(a)
	}
	if listFile != "" {
		b, err := os.ReadFile(listFile)
		if err != nil {
			return nil, err
		}
		addFrom(string(b))
	}
	return out, nil
}

func knownRecoverySet(a *archive.Archive, rep *catalog.Report) map[string]bool {
	known := map[string]bool{}
	if rep != nil {
		for _, l := range rep.Sessions() {
			known[strings.ToLower(l.File.ID)] = true
		}
	}
	if rows, err := a.Store.Sessions(); err == nil {
		for _, r := range rows {
			known[strings.ToLower(r.ID)] = true
		}
	}
	return known
}

func pullTeleportSession(claudeBin, target string, a *archive.Archive) recoverPullItem {
	tmpDir, err := os.MkdirTemp("", "skit-teleport-*")
	if err != nil {
		return recoverPullItem{Requested: target, Action: "failed", Error: err.Error()}
	}
	defer os.RemoveAll(tmpDir)

	// Initialize an empty git repo so `claude --teleport` never complains about a non-git or dirty working tree.
	_ = exec.Command("git", "-C", tmpDir, "init", "-q").Run()

	beforeRep, _ := catalog.Inspect()
	beforeIDs := map[string]bool{}
	if beforeRep != nil {
		for _, l := range beforeRep.Sessions() {
			beforeIDs[l.File.Path] = true
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, claudeBin, "--teleport", target)
	c.Dir = tmpDir
	c.Stdin = bytes.NewReader(nil)
	var stderr bytes.Buffer
	c.Stderr = &stderr
	_ = c.Run() // claude may exit non-zero on immediate EOF after writing the teleported jsonl; check disk below.

	afterRep, err := catalog.Inspect()
	if err != nil {
		return recoverPullItem{Requested: target, Action: "failed", Error: err.Error()}
	}
	tmpSlug := transcript.ProjectSlugForCwd(tmpDir)
	for _, l := range afterRep.Sessions() {
		if !beforeIDs[l.File.Path] || strings.Contains(l.Project.Slug, tmpSlug) || strings.EqualFold(l.File.ID, target) {
			res, iErr := a.Ingest(l, archive.Options{})
			if iErr != nil {
				return recoverPullItem{Requested: target, ID: l.File.ID, Action: "failed", Error: iErr.Error()}
			}
			row, _ := a.Store.Session(res.ID)
			origin := ""
			if row != nil {
				origin = row.OriginHost
			}
			return recoverPullItem{
				Requested: target,
				ID:        res.ID,
				Project:   res.Project,
				Origin:    origin,
				Action:    "recovered",
				Records:   res.Records,
			}
		}
	}
	msg := strings.TrimSpace(stderr.String())
	if msg == "" {
		msg = "claude --teleport did not write a session transcript on disk"
	}
	return recoverPullItem{Requested: target, Action: "failed", Error: msg}
}
