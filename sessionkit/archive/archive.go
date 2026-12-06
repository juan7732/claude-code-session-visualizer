// Package archive keeps a durable copy of every session: the raw JSONL lines,
// zstd-compressed and appended as the session grows, beside the index that
// summarises and searches them. Claude Code deletes transcripts after
// cleanupPeriodDays; this is where they live on.
//
//	<home>/skit.sqlite                                    the index (package store)
//	<home>/archive/<project>/<session>.jsonl.zst          raw lines, every record (api-request* too unless --strip-requests)
//	<home>/archive/<project>/<session>/subagents/*.jsonl.zst, *.meta.json
//	<home>/archive/<project>/<session>/tool-results/*     spilled tool outputs, as-is
//	<home>/archive/**/<copy>.prev-<time>                  an earlier copy that held more than the source does now
//
// The files are readable without skit: `zstd -dc <file>` gives the transcript back.
package archive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/catalog"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/home"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/pricing"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/stats"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/store"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/transcript"
)

// Archive is an open skit home.
type Archive struct {
	Home    string
	Store   *store.Store
	Pricing *pricing.Table

	cache *cache // parsed sessions, when EnableCache was called
}

// Open opens the archive under home.Dir().
func Open() (*Archive, error) {
	dir, err := home.Dir()
	if err != nil {
		return nil, err
	}
	return OpenAt(dir)
}

// OpenAt opens the archive under an explicit home directory.
func OpenAt(dir string) (*Archive, error) {
	st, err := store.Open(home.DBPath(dir))
	if err != nil {
		return nil, err
	}
	pt, err := pricing.LoadOrCreate(home.PricingPath(dir))
	if err != nil {
		st.Close()
		return nil, err
	}
	if err := st.UsePricingDigest(pt.Digest()); err != nil {
		st.Close()
		return nil, err
	}
	return &Archive{Home: dir, Store: st, Pricing: pt}, nil
}

func (a *Archive) pricing() *pricing.Table {
	if a != nil && a.Pricing != nil {
		return a.Pricing
	}
	return pricing.Starter()
}

// Close releases the index.
func (a *Archive) Close() error { return a.Store.Close() }

// Path is where a Claude Code session's raw copy lives.
func (a *Archive) Path(project, id string) string {
	return a.PathFor(transcript.HarnessClaude, project, id)
}

// PathFor is where a session's raw copy lives for the given harness.
// Antigravity sessions live under <home>/archive/antigravity/<project>/<id>.jsonl.zst.
func (a *Archive) PathFor(harness, project, id string) string {
	if harness == transcript.HarnessAntigravity {
		return filepath.Join(home.ArchiveDir(a.Home), transcript.HarnessAntigravity, project, id+".jsonl.zst")
	}
	return filepath.Join(home.ArchiveDir(a.Home), project, id+".jsonl.zst")
}

// Options for Ingest.
type Options struct {
	// StripRequests drops api-request* records (system prompt, tool
	// definitions, message bodies and parameters of every request) from the raw
	// copy. Off by default: the archive is lossless, and `skit context` needs
	// these records to explain what the model received (ADR 0007).
	StripRequests bool
	// Unforget clears a prior `skit forget` tombstone for this session before
	// archiving it again.
	Unforget bool
	// OriginHost overrides the machine name recorded for this session (e.g.
	// `--origin air` on `skit archive --from` or a remote sync bundle).
	OriginHost string
}

// Result says what Ingest did.
type Result struct {
	ID      string `json:"id"`
	Project string `json:"project"`
	Action  string `json:"action"` // archived | updated | unchanged | failed
	// Error says why, when Action is "failed".
	Error   string `json:"error,omitempty"`
	Records int    `json:"records"`
	Bytes   int64  `json:"bytes"` // source bytes covered by the raw copy
	Path    string `json:"path"`
	// Kept lists earlier copies that were renamed and kept because they held
	// lines the source no longer has (it shrank, or was replaced).
	Kept []string `json:"kept,omitempty"`
}

// Summary returns the indexed summary for a session on disk when the index is
// fresh for it, else parses the transcript, indexes the summary and returns
// it. fresh is true when no parsing was needed. This is list's cache.
func (a *Archive) Summary(l catalog.Located) (sum stats.Summary, fresh bool, err error) {
	row, err := a.Store.Session(l.File.ID)
	if err != nil {
		return sum, false, err
	}
	if row != nil && row.Schema == store.IndexedVersion && a.sourceMatches(row, l) {
		if json.Unmarshal(row.Summary, &sum) == nil {
			return sum, true, nil
		}
	}
	s, err := catalog.LoadSession(l)
	if err != nil {
		return sum, false, err
	}
	s.ApplyPricing(a.pricing())
	origin := resolveOriginHost(a.Home, "", s.OriginHost, row)
	s.OriginHost = origin
	sum = stats.Compute(s, l.Project.Slug, stats.Options{Pricing: a.pricing()})
	if row != nil && row.SupersededBy != "" {
		sum.SupersededBy = row.SupersededBy
	}
	r := rowFor(l, s, sum, row)
	// DECISION: an archived row from an earlier schema keeps its number. This
	// writes the summary only; the segments, files and uses the index holds for
	// an archived session are Ingest's to write, and it skips a row that says it
	// is current. Stamping it here left those tables empty after a schema step
	// whenever `list` ran before `archive` (found 2026-11-10).
	if row != nil && row.Archived() && row.Schema < store.IndexedVersion {
		r.Schema = row.Schema
	}
	return sum, false, a.Store.UpsertSummary(r)
}

func sourceSubFingerprint(l catalog.Located) string {
	fp := store.Fingerprint(l.File.Subagents, l.File.SubagentBytes)
	if l.File.MetaHash != "" {
		fp += ":" + l.File.MetaHash
	}
	return fp
}

func (a *Archive) sourceMatches(row *store.SessionRow, l catalog.Located) bool {
	return row.SourceSize == l.File.Bytes && row.SourceMtime == l.File.ModTime.UnixNano() &&
		row.SourceSub == sourceSubFingerprint(l)
}

func resolveOriginHost(homeDir, explicit, parsed string, existing *store.SessionRow) string {
	if explicit != "" {
		return home.NormalizeHost(explicit)
	}
	if parsed != "" {
		return home.NormalizeHost(parsed)
	}
	if existing != nil && existing.OriginHost != "" {
		return existing.OriginHost
	}
	return home.LocalHost(homeDir)
}

func rowFor(l catalog.Located, s *transcript.Session, sum stats.Summary, existing *store.SessionRow) store.SessionRow {
	if existing != nil && existing.SupersededBy != "" && sum.SupersededBy == "" {
		sum.SupersededBy = existing.SupersededBy
	}
	proj := sum.Project
	if proj == "" {
		proj = l.Project.Slug
	}
	b, _ := json.Marshal(sum)
	return store.SessionRow{
		ID: l.File.ID, Harness: sum.Harness, Project: proj, SourcePath: l.File.Path, SourceSize: l.File.Bytes, SourceMtime: l.File.ModTime.UnixNano(),
		SourceSub: sourceSubFingerprint(l), Records: s.Totals.Records, FirstAt: s.FirstAt, LastAt: s.LastAt,
		Title: sum.Title, OwnerAccount: s.OwnerAccount, OwnerOrg: s.OwnerOrg, Summary: b,
		OriginHost: sum.OriginHost, Recovered: sum.Recovered, SupersededBy: sum.SupersededBy,
	}
}

// Ingest archives one session: raw copy (appended from the last offset when the
// file only grew), companion files, segments for search, and the summary. It
// never makes the archive hold less than it did: see copy.go and ADR 0008.
func (a *Archive) Ingest(l catalog.Located, opt Options) (Result, error) {
	res := Result{ID: l.File.ID, Project: l.Project.Slug, Path: a.PathFor(l.File.Harness, l.Project.Slug, l.File.ID)}
	if err := os.MkdirAll(a.Home, 0o700); err != nil {
		return res, err
	}
	unlock, err := a.lock()
	if err != nil {
		return res, err
	}
	defer unlock()

	if opt.Unforget {
		if err := a.Unforget(l.File.ID); err != nil {
			return res, err
		}
	} else if a.IsForgotten(l.File.ID) {
		res.Action = "forgotten"
		return res, nil
	}

	keep := !opt.StripRequests
	fp := sourceFingerprint(l)
	row, err := a.Store.Session(l.File.ID)
	if err != nil {
		return res, err
	}
	// Unchanged means the copy was made from exactly this source state and is
	// still the size we left it. The row's source_* columns cannot answer this:
	// list refreshes them without copying anything.
	if row != nil && row.Archived() && row.KeepsRequests == keep && row.Schema == store.IndexedVersion && row.ArchivedFP == fp && row.ArchivePath == res.Path {
		if fi, err := os.Stat(row.ArchivePath); err == nil && fi.Size() == row.ArchiveSize {
			res.Action, res.Records, res.Bytes = "unchanged", row.Records, row.ArchivedBytes
			return res, nil
		}
	}
	// Through the cache when a reader holds this session: in `skit serve` the
	// client often has it open, and a second parse of a large one costs as
	// much again.
	loaded, err := a.loadSource(l, true)
	if err != nil {
		return res, err
	}
	// A reader has this session open and it has just been parsed again:
	// have the answers it will ask for ready before it asks. Never mutate
	// loaded.Session here: it may be shared with concurrent cache readers.
	go loaded.warm()
	s := loaded.Session
	origin := resolveOriginHost(a.Home, opt.OriginHost, s.OriginHost, row)
	rel := loaded.Relations()
	sum := stats.Compute(s, l.Project.Slug, stats.Options{Relations: rel, Pricing: a.pricing()})
	sum.OriginHost = origin
	res.Project = sum.Project
	if row != nil && row.Archived() && row.ArchivePath != "" {
		res.Path = row.ArchivePath
	} else if sum.Project != "" {
		res.Path = a.PathFor(l.File.Harness, sum.Project, l.File.ID)
	}

	st, kept, err := a.copyMain(l, row, res.Path, keep)
	if kept != "" {
		res.Kept = append(res.Kept, kept)
	}
	if err != nil {
		return res, err
	}
	allowSmaller := row != nil && row.Archived() && row.KeepsRequests && !keep
	var keptSub []string
	companionDst := filepath.Join(filepath.Dir(res.Path), l.File.ID)
	if s.Harness == transcript.HarnessAntigravity {
		keptSub, err = a.copyAntigravityCompanion(l, s, companionDst, keep, allowSmaller)
	} else {
		keptSub, err = a.copyCompanion(filepath.Join(filepath.Dir(l.File.Path), l.File.ID), companionDst, keep, allowSmaller)
		if err == nil {
			var keptFH []string
			keptFH, err = a.copyFileHistory(l.File.Path, l.File.ID, filepath.Join(companionDst, "file-history"))
			keptSub = append(keptSub, keptFH...)
		}
	}
	res.Kept = append(res.Kept, keptSub...)
	if err != nil {
		return res, err
	}

	if err := a.Store.UpsertSummary(rowFor(l, s, sum, row)); err != nil {
		return res, err
	}
	if err := a.Store.ReplaceSegments(l.File.ID, SegmentsWithRelations(s, rel)); err != nil {
		return res, err
	}
	// Once the index holds vectors, cut the replaced segments immediately so
	// unchanged text reconnects to its existing vectors by hash (and bumps the
	// vector generation for skit serve) without waiting for the next embed pass.
	if src, err := a.Store.VectorSource(); err != nil {
		return res, err
	} else if src != "" {
		if _, err := a.ChunkSession(context.Background(), l.File.ID); err != nil {
			return res, err
		}
	}
	if err := a.Store.ReplaceFiles(l.File.ID, fileRows(rel)); err != nil {
		return res, err
	}
	if err := a.Store.ReplaceArtifacts(l.File.ID, collectArtifactRows(l, s, res.Path)); err != nil {
		return res, err
	}
	uses, offered := primitiveRows(transcript.PrimitivesOf(s))
	if err := a.Store.ReplacePrimitives(l.File.ID, uses, offered); err != nil {
		return res, err
	}
	st.Fingerprint = fp
	if err := a.Store.SetArchive(l.File.ID, st); err != nil {
		return res, err
	}
	_, _ = a.ReconcileSuperseded()
	res.Action = "archived"
	if row != nil && row.Archived() {
		res.Action = "updated"
	}
	res.Records, res.Bytes = s.Totals.Records, st.Bytes
	return res, nil
}

// Load rebuilds a session from its archived copy.
func (a *Archive) Load(id string) (*transcript.Session, *store.SessionRow, error) {
	row, err := a.Store.Session(id)
	if err != nil {
		return nil, nil, err
	}
	if row == nil || !row.Archived() {
		return nil, row, fmt.Errorf("session %s is not archived", id)
	}
	s, err := parseZstWithHarness(row.ArchivePath, row.Harness)
	if err != nil {
		return nil, row, err
	}
	s.SetCanonicalID(id)
	if row.Harness != "" {
		s.Harness = row.Harness
	} else if s.Harness == "" {
		s.Harness = transcript.HarnessClaude
	}
	s.Path = row.ArchivePath
	companionDir := filepath.Join(filepath.Dir(row.ArchivePath), id)
	if s.Harness == transcript.HarnessAntigravity {
		restoreAntigravityMeta(s, companionDir)
	}
	subdir := filepath.Join(companionDir, "subagents")
	entries, err := os.ReadDir(subdir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, row, err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl.zst") {
			continue
		}
		p := filepath.Join(subdir, e.Name())
		sub, err := parseZstWithHarness(p, s.Harness)
		if err != nil {
			return nil, row, fmt.Errorf("%s: %w", p, err)
		}
		sub.Path = p
		agentID := strings.TrimSuffix(strings.TrimPrefix(e.Name(), "agent-"), ".jsonl.zst")
		sub.ID = agentID
		sa := &transcript.Subagent{Path: p, Session: sub, AgentID: agentID}
		if len(sub.Records) > 0 && sub.Records[0].AgentID != "" {
			sa.AgentID = sub.Records[0].AgentID
		}
		if b, err := os.ReadFile(strings.TrimSuffix(p, ".jsonl.zst") + ".meta.json"); err == nil {
			var m transcript.SubagentMeta
			if json.Unmarshal(b, &m) == nil {
				sa.Meta = &m
				sa.ToolUseID = m.ToolUseID
				if s.Harness == transcript.HarnessAntigravity && sub.Title == "" && m.Description != "" {
					sub.Title = m.Description
				}
			}
		}
		if s.Harness == transcript.HarnessAntigravity && len(s.Cwds) > 0 && len(sub.Cwds) == 0 {
			sub.Cwd = s.Cwd
			sub.Cwds = append([]string(nil), s.Cwds...)
		}
		s.AttachSubagent(sa)
	}
	if row.OriginHost != "" && s.OriginHost == "" {
		s.OriginHost = row.OriginHost
	}
	s.ApplyPricing(a.pricing())
	return s, row, nil
}

func parseZstWithHarness(path, harness string) (*transcript.Session, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	dec, err := zstd.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer dec.Close()
	if harness == transcript.HarnessAntigravity {
		return transcript.ParseAntigravity(dec)
	}
	return transcript.Parse(dec)
}

// Segments turns a session (and its subagents) into searchable pieces: one per
// content block with text, kinds prompt | context | assistant | thinking |
// tool_use | tool_result | summary | file. Tool results are capped so one giant
// output cannot dominate the index.
func Segments(s *transcript.Session) []store.Segment {
	return SegmentsWithRelations(s, s.Relations())
}

// SegmentsWithRelations is Segments when the caller has already derived `rel`.
func SegmentsWithRelations(s *transcript.Session, rel *transcript.Relations) []store.Segment {
	var out []store.Segment
	add := func(sess *transcript.Session, agent string) {
		for _, p := range sess.Prompts {
			turn := turnOfPrompt(sess, p)
			if t := strings.TrimSpace(p.Text); t != "" {
				out = append(out, store.Segment{Session: s.ID, Agent: agent, Turn: turn, Action: -1, UUID: p.UUID, Kind: "prompt", At: p.At, Text: t})
			}
			for _, b := range p.Context {
				out = append(out, store.Segment{Session: s.ID, Agent: agent, Turn: turn, Action: -1, UUID: p.UUID, Kind: "context", Tool: transcript.InjectedKind(b.Text), At: p.At, Text: capText(b.Text)})
			}
		}
		for _, a := range sess.Actions {
			for _, b := range a.Blocks {
				switch b.Type {
				case "text":
					if txt := strings.TrimSpace(b.Text); txt != "" {
						out = append(out, store.Segment{Session: s.ID, Agent: agent, Turn: a.Turn, Action: a.Index, Kind: "assistant", At: a.At, Text: txt})
					}
				case "thinking":
					if txt := strings.TrimSpace(b.Thinking); txt != "" {
						out = append(out, store.Segment{Session: s.ID, Agent: agent, Turn: a.Turn, Action: a.Index, Kind: "thinking", At: a.At, Text: capText(txt)})
					}
				case "tool_use":
					out = append(out, store.Segment{Session: s.ID, Agent: agent, Turn: a.Turn, Action: a.Index, Kind: "tool_use", Tool: b.Name, At: a.At, Text: b.Name + " " + capText(string(b.Input))})
				}
			}
			for _, c := range a.ToolCalls {
				if !c.Paired {
					continue
				}
				if txt := strings.TrimSpace(c.ResultText()); txt != "" {
					out = append(out, store.Segment{Session: s.ID, Agent: agent, Turn: a.Turn, Action: a.Index, Kind: "tool_result", Tool: c.Name, At: c.EndedAt, Text: capText(txt)})
				}
			}
		}
		for _, c := range sess.Compactions {
			if c.SummaryTxt != "" {
				out = append(out, store.Segment{Session: s.ID, Agent: agent, Turn: -1, Action: -1, Kind: "summary", At: c.At, Text: capText(c.SummaryTxt)})
			}
		}
	}
	add(s, "")
	for _, sa := range s.Subagents {
		if sa.Session != nil {
			add(sa.Session, sa.AgentID)
		}
	}
	if rel != nil {
		for _, f := range rel.Files {
			type turnFileTouch struct {
				turn   int
				action int
				at     time.Time
				mode   string
			}
			var byTurn []turnFileTouch
			idxByTurn := map[int]int{}
			for _, tc := range f.Touches {
				if pos, ok := idxByTurn[tc.Turn]; ok {
					if tc.Mode == "write" {
						byTurn[pos].mode = "write"
					}
					continue
				}
				idxByTurn[tc.Turn] = len(byTurn)
				byTurn = append(byTurn, turnFileTouch{turn: tc.Turn, action: tc.Action, at: tc.At, mode: tc.Mode})
			}
			text := f.Path
			if len(f.Places) > 0 && f.Places[0] != "" && f.Places[0] != f.Path {
				text = f.Path + "\n" + f.Places[0]
			}
			for _, tf := range byTurn {
				out = append(out, store.Segment{
					Session: s.ID,
					Turn:    tf.turn,
					Action:  tf.action,
					Kind:    "file",
					Tool:    tf.mode,
					At:      tf.at,
					Text:    text,
				})
			}
		}
	}
	return out
}

func turnOfPrompt(s *transcript.Session, p *transcript.Prompt) int {
	for _, t := range s.Turns {
		if t.Prompt == p {
			return t.Index
		}
	}
	return -1
}

// maxSegmentText caps one segment's indexed text, in bytes (cut at a character).
const maxSegmentText = 100_000

func capText(t string) string {
	if len(t) <= maxSegmentText {
		return t
	}
	cut := maxSegmentText
	for cut > 0 && cut < len(t) && t[cut]&0xC0 == 0x80 {
		cut--
	}
	return t[:cut] + "\n… (truncated for the index)"
}

// Since reports how long ago a session was archived, for humans.
func Since(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	return stats.FormatDuration(time.Since(t)) + " ago"
}
