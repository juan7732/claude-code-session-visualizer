package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/archive"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/home"
	skitsync "github.com/juan7732/claude-code-session-visualizer/sessionkit/sync"
)

func newSync() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sync",
		Short: "Configure and run opt-in archive sync with a remote skitd vault (ADR 0013)",
		Long: `sync connects this machine's ~/.sessionkit archive to a self-hosted skitd
server (e.g. https://skit.jojos.local on your home cluster).

By default sync is asymmetric:
  • Push: 100% of non-forgotten archived sessions (+ companions, vectors, and annotations)
  • Pull: sessions active within the last --pull-days (default 90), with on-demand
          'skit sync pull <id>' for older sessions vaulted on skitd.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runSyncStatus(cmd)
		},
	}
	cmd.AddCommand(newSyncStatus(), newSyncSetup(), newSyncRun(), newSyncPull(), newSyncDisable())
	return cmd
}

func newSyncStatus() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show sync configuration, last sync result, and remote vault summary",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runSyncStatus(cmd)
		},
	}
}

func runSyncStatus(cmd *cobra.Command) error {
	a, err := archive.Open()
	if err != nil {
		return err
	}
	defer a.Close()
	rep, err := skitsync.Status(a)
	if err != nil {
		return err
	}
	if jsonWanted(cmd) {
		return writeJSON(cmd.OutOrStdout(), rep)
	}
	w := cmd.OutOrStdout()
	if !rep.Configured {
		fmt.Fprintf(w, "sync: disabled (not configured · local device %q)\n", rep.Device)
		fmt.Fprintln(w, "  run: skit sync setup https://skit.jojos.local --token-stdin")
		return nil
	}
	state := "enabled"
	if !rep.Enabled {
		state = "paused"
	}
	pullPolicy := fmt.Sprintf("auto-pull last %d days", rep.PullDays)
	if rep.PullDays == 0 {
		pullPolicy = "push-only (manual pull)"
	} else if rep.PullDays < 0 {
		pullPolicy = "auto-pull all sessions"
	}
	fmt.Fprintf(w, "sync: %s → %s (device %s · %s · token=%v)\n", state, rep.URL, rep.Device, pullPolicy, rep.HasToken)
	if rep.LastResult != nil {
		lr := rep.LastResult
		if lr.Error != "" {
			fmt.Fprintf(w, "  last attempt %s: %s\n", localTime(lr.At), lr.Error)
		} else {
			fmt.Fprintf(w, "  last sync    %s: pushed %d, pulled %d, %d vaulted (%d remote-only older sessions)\n",
				localTime(lr.At), lr.Pushed, lr.Pulled, lr.RemoteVaulted, lr.OlderOnServer)
		}
	}
	return nil
}

func newSyncSetup() *cobra.Command {
	var device string
	var pullDays int
	var tokenStdin bool
	cmd := &cobra.Command{
		Use:     "setup <url>",
		Short:   "Point sync at a skitd URL, store its Bearer token in Keychain, and enable sync",
		Example: "  printf '%s' \"$TOKEN\" | skit sync setup https://skit.jojos.local --token-stdin\n  skit sync setup https://skit.jojos.local --device mbp-1 --pull-days 90",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := home.Dir()
			if err != nil {
				return err
			}
			cfg, _, _ := skitsync.LoadConfig(dir)
			cfg.URL = strings.TrimRight(strings.TrimSpace(args[0]), "/")
			cfg.Enabled = true
			if device != "" {
				cfg.Device = home.NormalizeHost(device)
			} else if cfg.Device == "" {
				cfg.Device = home.LocalHost(dir)
			}
			cfg.PullDays = pullDays

			if tokenStdin {
				raw, err := io.ReadAll(bufio.NewReader(cmd.InOrStdin()))
				if err != nil {
					return err
				}
				tok := strings.TrimSpace(string(raw))
				if tok == "" {
					return errors.New("--token-stdin read an empty token")
				}
				if err := skitsync.StoreToken(dir, cfg.URL, tok); err != nil {
					return err
				}
			}
			if err := skitsync.SaveConfig(dir, cfg); err != nil {
				return err
			}
			a, err := archive.OpenAt(dir)
			if err != nil {
				return err
			}
			defer a.Close()
			rep, err := skitsync.Status(a)
			if err != nil {
				return err
			}
			if jsonWanted(cmd) {
				return writeJSON(cmd.OutOrStdout(), rep)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "configured sync → %s (device %s, pull_days=%d, token=%v)\n",
				rep.URL, rep.Device, rep.PullDays, rep.HasToken)
			return nil
		},
	}
	cmd.Flags().StringVar(&device, "device", "", "short machine name recorded as origin_host (defaults to hostname)")
	cmd.Flags().IntVar(&pullDays, "pull-days", skitsync.DefaultPullDays, "days of recent remote sessions to auto-pull (0 = push-only, -1 = all)")
	cmd.Flags().BoolVar(&tokenStdin, "token-stdin", false, "read the skitd Bearer token from stdin and store it in Keychain")
	return cmd
}

func newSyncRun() *cobra.Command {
	var pushOnly, all bool
	var pullDays int
	cmd := &cobra.Command{
		Use:   "run",
		Short: "Run one push + pull sync pass with skitd now",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := archive.Open()
			if err != nil {
				return err
			}
			defer a.Close()
			opt := skitsync.RunOptions{PushOnly: pushOnly, PullAll: all}
			if cmd.Flags().Changed("pull-days") {
				opt.PullDaysOverride = &pullDays
			}
			res, err := skitsync.Sync(context.Background(), a, opt)
			if err != nil {
				return err
			}
			if jsonWanted(cmd) {
				return writeJSON(cmd.OutOrStdout(), res)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "synced with %s (%d ms): pushed %d, pulled %d, unchanged %d · %d vaulted (%d older on server)\n",
				res.URL, res.DurationMs, res.Pushed, res.Pulled, res.Unchanged, res.RemoteVaulted, res.OlderOnServer)
			return nil
		},
	}
	cmd.Flags().BoolVar(&pushOnly, "push-only", false, "push local archives without pulling any remote sessions")
	cmd.Flags().BoolVar(&all, "all", false, "pull every vaulted session regardless of age")
	cmd.Flags().IntVar(&pullDays, "pull-days", skitsync.DefaultPullDays, "override pull window (in days) for this run")
	return cmd
}

func newSyncPull() *cobra.Command {
	var days int
	var all bool
	cmd := &cobra.Command{
		Use:     "pull [session-id]",
		Short:   "Pull one named session (or a wider day window / --all) from skitd onto this Mac",
		Example: "  skit sync pull 36086585\n  skit sync pull --days 180\n  skit sync pull --all",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := archive.Open()
			if err != nil {
				return err
			}
			defer a.Close()
			opt := skitsync.RunOptions{PullAll: all}
			if len(args) == 1 {
				opt.SessionID = args[0]
			} else if cmd.Flags().Changed("days") {
				opt.PullDaysOverride = &days
			} else if !all {
				return errors.New("pass a session id, --days N, or --all")
			}
			res, err := skitsync.Sync(context.Background(), a, opt)
			if err != nil {
				return err
			}
			if jsonWanted(cmd) {
				return writeJSON(cmd.OutOrStdout(), res)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "pulled %d session(s) from %s (%d ms)\n", res.Pulled, res.URL, res.DurationMs)
			return nil
		},
	}
	cmd.Flags().IntVar(&days, "days", 180, "pull remote sessions active within this many days")
	cmd.Flags().BoolVar(&all, "all", false, "pull all sessions held on skitd")
	return cmd
}

func newSyncDisable() *cobra.Command {
	return &cobra.Command{
		Use:   "disable",
		Short: "Pause automatic sync with skitd (leaves local archives and Keychain token untouched)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			dir, err := home.Dir()
			if err != nil {
				return err
			}
			cfg, _, err := skitsync.LoadConfig(dir)
			if err != nil {
				return err
			}
			cfg.Enabled = false
			if err := skitsync.SaveConfig(dir, cfg); err != nil {
				return err
			}
			if jsonWanted(cmd) {
				return writeJSON(cmd.OutOrStdout(), cfg)
			}
			fmt.Fprintln(cmd.OutOrStdout(), "sync paused (local archive untouched)")
			return nil
		},
	}
}
