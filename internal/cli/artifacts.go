package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/archive"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/catalog"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/store"
)

func newArtifacts() *cobra.Command {
	var project, kind, query, content string
	cmd := &cobra.Command{
		Use:   "artifacts [session]",
		Short: "List or read Antigravity deliverables created under brain/<id>/*",
		Long: `artifacts lists structured deliverables created in Antigravity conversations
(plans, reports, Mermaid architecture docs, HTML widgets, and generated images),
across every archived and live session or within a single session.

With <session> and --content <name>, prints that deliverable's text (or metadata
and text with --json), reading from the archived mirror when the live file is gone.`,
		Example: "  skit artifacts\n  skit artifacts --kind markdown -q roadmap\n  skit artifacts 15fb0f64\n  skit artifacts 15fb0f64 --content slice_d_and_backlog_plan.md",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if content != "" && len(args) == 0 {
				return fmt.Errorf("--content needs a <session> argument")
			}
			if len(args) == 1 && content != "" {
				r, err := resolve(cmd, args[0])
				if err != nil {
					return err
				}
				a, err := archive.Open()
				if err != nil {
					return err
				}
				defer a.Close()
				doc, raw, err := a.ReadArtifact(r, content)
				if err != nil {
					return err
				}
				if jsonWanted(cmd) {
					return writeJSON(cmd.OutOrStdout(), doc)
				}
				if !doc.Exists {
					return fmt.Errorf("artifact %q is no longer on disk (%s)", content, doc.Reason)
				}
				if doc.Reason == "binary" {
					_, err = cmd.OutOrStdout().Write(raw)
					return err
				}
				fmt.Fprint(cmd.OutOrStdout(), doc.Text)
				return nil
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

			filter := store.ArtifactFilter{Project: project, Kind: kind, Query: query}
			if len(args) == 1 {
				if r, rerr := resolve(cmd, args[0]); rerr == nil {
					filter.Session = r.Session.ID
				} else {
					filter.Session = args[0]
				}
			}
			items, err := a.Artifacts(rep, filter)
			if err != nil {
				return err
			}
			if jsonWanted(cmd) {
				return writeJSON(cmd.OutOrStdout(), items)
			}
			w := cmd.OutOrStdout()
			if len(items) == 0 {
				fmt.Fprintln(w, "No artifacts found.")
				return nil
			}
			fmt.Fprintf(w, "%-10s %-10s %9s  %-28s  %s\n", "SESSION", "KIND", "SIZE", "ARTIFACT", "SESSION TITLE / SUMMARY")
			for _, it := range items {
				shortID := it.Session
				if len(shortID) > 8 {
					shortID = shortID[:8]
				}
				kindTag := it.Kind
				if it.HasMermaid {
					kindTag += "+mmd"
				}
				note := it.SessionTitle
				if it.Summary != "" {
					first := strings.SplitN(strings.TrimSpace(it.Summary), "\n", 2)[0]
					note += " — " + truncate(first, 56)
				}
				fmt.Fprintf(w, "%-10s %-10s %9s  %-28s  %s\n",
					shortID, kindTag, humanBytes(it.Bytes), truncate(it.Name, 28), truncate(note, 72))
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&project, "project", "p", "", "narrow to projects whose slug contains this string")
	cmd.Flags().StringVarP(&kind, "kind", "k", "", "narrow to kind: markdown, image, html, data, other")
	cmd.Flags().StringVarP(&query, "query", "q", "", "match artifact name, summary, or session title")
	cmd.Flags().StringVar(&content, "content", "", "with <session>: print the named artifact's content")
	return cmd
}
