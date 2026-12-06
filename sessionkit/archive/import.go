package archive

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/annotate"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/catalog"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/home"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/stats"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/store"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/transcript"
)

// CompanionBlob is one auxiliary file inside `<archive>/<project>/<id>/`
// (subagent zst/meta, spilled tool output, artifact, media, or file-history).
type CompanionBlob struct {
	RelPath string `json:"rel_path"`
	Data    []byte `json:"data"`
}

// SessionBundle packages a single archived session, its companions, optional
// content-addressed vectors, and human annotations for cross-machine import
// and `skitd` sync (#15 / ADR 0013).
type SessionBundle struct {
	ID            string               `json:"id"`
	Harness       string               `json:"harness"`
	Project       string               `json:"project"`
	OriginHost    string               `json:"origin_host,omitempty"`
	Recovered     bool                 `json:"recovered,omitempty"`
	KeepsRequests bool                 `json:"keeps_requests"`
	Records       int                  `json:"records"`
	ArchivedBytes int64                `json:"archived_bytes"`
	FirstAt       time.Time            `json:"first_at"`
	LastAt        time.Time            `json:"last_at"`
	ArchiveSHA256 string               `json:"archive_sha256"`
	ArchiveZst    []byte               `json:"archive_zst"`
	Companions    []CompanionBlob      `json:"companions,omitempty"`
	VectorSource  string               `json:"vector_source,omitempty"`
	Vectors       []store.VectorPair   `json:"vectors,omitempty"`
	Annotation    *annotate.Annotation `json:"annotation,omitempty"`
}

// ReconcileSuperseded detects duplicate or earlier subset `claude --teleport`
// pulls of the same conversation across indexed sessions and marks redundant
// pulls with `superseded_by = <canonical session id>` (#15). Raw `.jsonl.zst`
// files stay untouched on disk (ADR 0008).
func (a *Archive) ReconcileSuperseded() (map[string]string, error) {
	rows, err := a.Store.Sessions()
	if err != nil {
		return nil, err
	}
	forgotten := a.ForgottenSet()
	type info struct {
		id         string
		lastAt     time.Time
		recovered  bool
		firstMsgID string
		msgCount   int
		msgSet     map[string]bool
	}
	var all []info
	hasRecovered := false
	for _, r := range rows {
		if forgotten[r.ID] {
			continue
		}
		var aux struct {
			Recovered      bool     `json:"recovered"`
			FirstMessageID string   `json:"first_message_id"`
			MessageIDCount int      `json:"message_id_count"`
			TeleportMsgIDs []string `json:"teleport_msg_ids"`
		}
		if json.Unmarshal(r.Summary, &aux) != nil {
			continue
		}
		rec := r.Recovered || aux.Recovered
		if rec {
			hasRecovered = true
		}
		var set map[string]bool
		if rec && len(aux.TeleportMsgIDs) > 0 {
			set = make(map[string]bool, len(aux.TeleportMsgIDs))
			for _, m := range aux.TeleportMsgIDs {
				set[m] = true
			}
		}
		all = append(all, info{
			id:         r.ID,
			lastAt:     r.LastAt,
			recovered:  rec,
			firstMsgID: aux.FirstMessageID,
			msgCount:   aux.MessageIDCount,
			msgSet:     set,
		})
	}
	if !hasRecovered {
		return map[string]string{}, nil
	}

	updates := map[string]string{}
	superseded := map[string]string{}

	// Pass 1: a native (non-recovered) local session supersedes any teleported
	// reconstruction of the same conversation (`first_message_id` match with at
	// least as many messages — Tenet 1).
	for _, cand := range all {
		if !cand.recovered || cand.firstMsgID == "" {
			continue
		}
		for _, nat := range all {
			if nat.recovered || nat.id == cand.id || nat.firstMsgID != cand.firstMsgID {
				continue
			}
			if nat.msgCount >= cand.msgCount {
				superseded[cand.id] = nat.id
				break
			}
		}
	}

	// Pass 2: among recovered teleport sessions, session A is superseded by B
	// when M_A is a subset of M_B (strictly smaller, or equal size and B is
	// newer / lexicographically earlier).
	for _, cand := range all {
		if !cand.recovered || len(cand.msgSet) == 0 || superseded[cand.id] != "" {
			continue
		}
		bestID := ""
		bestCount := 0
		var bestLast time.Time
		for _, other := range all {
			if !other.recovered || other.id == cand.id || superseded[other.id] != "" || len(other.msgSet) < len(cand.msgSet) {
				continue
			}
			if !isSubset(cand.msgSet, other.msgSet) {
				continue
			}
			if len(other.msgSet) == len(cand.msgSet) {
				// Tie-break identical pulls deterministically: newer LastAt wins, else smaller ID.
				if cand.lastAt.After(other.lastAt) || (cand.lastAt.Equal(other.lastAt) && cand.id < other.id) {
					continue
				}
			}
			if bestID == "" || len(other.msgSet) > bestCount || (len(other.msgSet) == bestCount && other.lastAt.After(bestLast)) {
				bestID = other.id
				bestCount = len(other.msgSet)
				bestLast = other.lastAt
			}
		}
		if bestID != "" {
			superseded[cand.id] = bestID
		}
	}

	// Follow transitive chains (A -> B -> C becomes A -> C) and record updates.
	for _, item := range all {
		target := superseded[item.id]
		for steps := 0; target != "" && superseded[target] != "" && steps < 8; steps++ {
			target = superseded[target]
		}
		if target == item.id {
			target = ""
		}
		updates[item.id] = target
	}
	if err := a.Store.SetSuperseded(updates); err != nil {
		return nil, err
	}
	return updates, nil
}

func isSubset(sub, sup map[string]bool) bool {
	if len(sub) > len(sup) {
		return false
	}
	for k := range sub {
		if !sup[k] {
			return false
		}
	}
	return true
}

// ExportBundle packages an archived session from `a` into a self-contained SessionBundle.
func (a *Archive) ExportBundle(id string, includeVectors bool) (*SessionBundle, error) {
	row, err := a.Store.Session(id)
	if err != nil {
		return nil, err
	}
	if row == nil || !row.Archived() {
		return nil, fmt.Errorf("session %s is not archived", id)
	}
	zstBytes, err := os.ReadFile(row.ArchivePath)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(zstBytes)
	origin := row.OriginHost
	if origin == "" {
		origin = home.LocalHost(a.Home)
	}
	b := &SessionBundle{
		ID:            row.ID,
		Harness:       row.Harness,
		Project:       row.Project,
		OriginHost:    origin,
		Recovered:     row.Recovered,
		KeepsRequests: row.KeepsRequests,
		Records:       row.Records,
		ArchivedBytes: row.ArchivedBytes,
		FirstAt:       row.FirstAt,
		LastAt:        row.LastAt,
		ArchiveSHA256: hex.EncodeToString(sum[:]),
		ArchiveZst:    zstBytes,
	}
	companionDir := filepath.Join(filepath.Dir(row.ArchivePath), row.ID)
	if st, err := os.Stat(companionDir); err == nil && st.IsDir() {
		_ = filepath.WalkDir(companionDir, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() {
				return nil
			}
			if strings.Contains(d.Name(), ".prev-") || strings.HasSuffix(d.Name(), ".tmp") {
				return nil
			}
			rel, rErr := filepath.Rel(companionDir, path)
			if rErr != nil {
				return nil
			}
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				return nil
			}
			b.Companions = append(b.Companions, CompanionBlob{RelPath: filepath.ToSlash(rel), Data: data})
			return nil
		})
		sort.Slice(b.Companions, func(i, j int) bool { return b.Companions[i].RelPath < b.Companions[j].RelPath })
	}
	if includeVectors {
		if vSrc, vecs, vErr := a.Store.SessionVectors(id); vErr == nil && vSrc != "" && len(vecs) > 0 {
			b.VectorSource = vSrc
			b.Vectors = vecs
		}
	}
	if ann, aErr := annotate.Get(a.Home, id); aErr == nil && (ann.Pinned || len(ann.Tags) > 0 || len(ann.Notes) > 0) {
		b.Annotation = &ann
	}
	return b, nil
}

// ImportBundle writes and indexes a SessionBundle into `a` under ADR 0008
// non-shrinking rules. It never overwrites a fuller local archive with a
// thinner incoming one (preserving the thinner or divergent copy as `.prev-*`).
func (a *Archive) ImportBundle(b *SessionBundle, opt Options) (Result, error) {
	if b == nil || strings.TrimSpace(b.ID) == "" {
		return Result{}, errors.New("empty session bundle")
	}
	if !isSafeBundleToken(b.ID) {
		return Result{}, fmt.Errorf("unsafe session id %q", b.ID)
	}
	harness := b.Harness
	if harness == "" {
		harness = transcript.HarnessClaude
	}
	project := strings.TrimSpace(b.Project)
	if project == "" || !isSafeBundleToken(project) {
		project = "imported"
	}
	res := Result{ID: b.ID, Project: project, Path: a.PathFor(harness, project, b.ID)}
	if err := os.MkdirAll(a.Home, 0o700); err != nil {
		return res, err
	}
	unlock, err := a.lock()
	if err != nil {
		return res, err
	}
	defer unlock()

	if opt.Unforget {
		if err := a.Unforget(b.ID); err != nil {
			return res, err
		}
	} else if a.IsForgotten(b.ID) {
		res.Action = "forgotten"
		return res, nil
	}

	if len(b.ArchiveZst) == 0 {
		return res, errors.New("bundle archive_zst is empty")
	}
	actualSum := sha256.Sum256(b.ArchiveZst)
	actualHex := hex.EncodeToString(actualSum[:])
	if b.ArchiveSHA256 != "" && !strings.EqualFold(b.ArchiveSHA256, actualHex) {
		return res, fmt.Errorf("bundle sha256 mismatch: got %s, want %s", actualHex, b.ArchiveSHA256)
	}

	// Verify the zstd stream decodes cleanly before touching disk.
	dec, err := zstd.NewReader(bytes.NewReader(b.ArchiveZst))
	if err != nil {
		return res, fmt.Errorf("invalid zstd archive: %w", err)
	}
	rawBytes, err := ioReadAllCap(dec, 512<<20)
	dec.Close()
	if err != nil {
		return res, fmt.Errorf("decompressing bundle: %w", err)
	}
	var incomingSess *transcript.Session
	if harness == transcript.HarnessAntigravity {
		incomingSess, err = transcript.ParseAntigravity(bytes.NewReader(rawBytes))
	} else {
		incomingSess, err = transcript.Parse(bytes.NewReader(rawBytes))
	}
	if err != nil {
		return res, fmt.Errorf("parsing bundle transcript: %w", err)
	}
	incomingSess.SetCanonicalID(b.ID)

	row, err := a.Store.Session(b.ID)
	if err != nil {
		return res, err
	}
	if row != nil && row.Archived() && row.ArchivePath != "" {
		res.Path = row.ArchivePath
	}
	companionDst := filepath.Join(filepath.Dir(res.Path), b.ID)

	// Merge annotations even when the transcript itself is unchanged.
	if b.Annotation != nil {
		_, _ = annotate.Merge(a.Home, map[string]annotate.Annotation{b.ID: *b.Annotation})
	}

	if row != nil && row.Archived() {
		if existingBytes, rErr := os.ReadFile(row.ArchivePath); rErr == nil {
			existingSum := sha256.Sum256(existingBytes)
			if hex.EncodeToString(existingSum[:]) == actualHex && row.Schema == store.IndexedVersion {
				if err := writeCompanionsAtomic(companionDst, b.Companions); err != nil {
					return res, err
				}
				if b.VectorSource != "" && len(b.Vectors) > 0 {
					_, _ = a.Store.PutSyncedVectors(b.VectorSource, b.Vectors)
				}
				res.Action, res.Records, res.Bytes = "unchanged", row.Records, row.ArchivedBytes
				return res, nil
			}
			// ADR 0008: never replace a fuller copy with a thinner one.
			if existingSess, _, lErr := a.Load(b.ID); lErr == nil && existingSess != nil {
				if existingSess.Totals.Records > incomingSess.Totals.Records {
					tag := home.NormalizeHost(b.OriginHost)
					if tag == "" {
						tag = "remote"
					}
					prevPath := fmt.Sprintf("%s.prev-%s-%s", row.ArchivePath, tag, time.Now().UTC().Format("20060102T150405Z"))
					_ = writeFileAtomic(prevPath, b.ArchiveZst)
					res.Kept = append(res.Kept, prevPath)
					if b.VectorSource != "" && len(b.Vectors) > 0 {
						_, _ = a.Store.PutSyncedVectors(b.VectorSource, b.Vectors)
					}
					res.Action, res.Records, res.Bytes = "unchanged", row.Records, row.ArchivedBytes
					return res, nil
				}
				if existingSess.LastAt.After(incomingSess.LastAt) {
					prevPath := fmt.Sprintf("%s.prev-%s", row.ArchivePath, time.Now().UTC().Format("20060102T150405Z"))
					if cpErr := writeFileAtomic(prevPath, existingBytes); cpErr == nil {
						res.Kept = append(res.Kept, prevPath)
					}
				}
			}
		}
	}

	if err := writeFileAtomic(res.Path, b.ArchiveZst); err != nil {
		return res, err
	}
	if err := writeCompanionsAtomic(companionDst, b.Companions); err != nil {
		return res, err
	}

	// Re-load from disk so subagents & Antigravity metadata in companionDst are attached identically to Load().
	origin := opt.OriginHost
	if origin == "" {
		origin = b.OriginHost
	}
	origin = resolveOriginHost(a.Home, origin, incomingSess.OriginHost, row)

	// Bootstrap a minimal row so Load() can read from res.Path.
	incomingSess.OriginHost = origin
	if b.Recovered {
		incomingSess.Recovered = true
	}
	bootstrapSum := stats.Compute(incomingSess, project, stats.Options{Pricing: a.pricing()})
	bootstrapBytes, _ := json.Marshal(bootstrapSum)
	bootRow := store.SessionRow{
		ID: b.ID, Harness: harness, Project: bootstrapSum.Project, SourcePath: res.Path,
		SourceSize: int64(len(rawBytes)), SourceMtime: incomingSess.LastAt.UnixNano(),
		Records: incomingSess.Totals.Records, FirstAt: incomingSess.FirstAt, LastAt: incomingSess.LastAt,
		Title: bootstrapSum.Title, OwnerAccount: incomingSess.OwnerAccount, OwnerOrg: incomingSess.OwnerOrg,
		Summary: bootstrapBytes, OriginHost: origin, Recovered: incomingSess.Recovered,
	}
	if row != nil {
		bootRow.SupersededBy = row.SupersededBy
	}
	if err := a.Store.UpsertSummary(bootRow); err != nil {
		return res, err
	}
	st := store.ArchiveState{
		Path:          res.Path,
		Bytes:         int64(len(rawBytes)),
		Size:          int64(len(b.ArchiveZst)),
		Tail:          tailHashBytes(rawBytes),
		Fingerprint:   fmt.Sprintf("bundle:%s", actualHex[:16]),
		KeepsRequests: b.KeepsRequests,
	}
	if err := a.Store.SetArchive(b.ID, st); err != nil {
		return res, err
	}

	// Reload complete session with attached subagents + Antigravity companion metadata.
	fullSess, _, err := a.Load(b.ID)
	if err != nil {
		fullSess = incomingSess
	}
	fullSess.OriginHost = origin
	if b.Recovered {
		fullSess.Recovered = true
	}
	rel := fullSess.Relations()
	sum := stats.Compute(fullSess, bootstrapSum.Project, stats.Options{Relations: rel, Pricing: a.pricing()})
	if row != nil && row.SupersededBy != "" {
		sum.SupersededBy = row.SupersededBy
	}
	sumBytes, _ := json.Marshal(sum)
	bootRow.Project = sum.Project
	bootRow.Title = sum.Title
	bootRow.Summary = sumBytes
	bootRow.OriginHost = sum.OriginHost
	bootRow.Recovered = sum.Recovered
	if err := a.Store.UpsertSummary(bootRow); err != nil {
		return res, err
	}
	if err := a.Store.ReplaceSegments(b.ID, SegmentsWithRelations(fullSess, rel)); err != nil {
		return res, err
	}
	if b.VectorSource != "" && len(b.Vectors) > 0 {
		_, _ = a.Store.PutSyncedVectors(b.VectorSource, b.Vectors)
	}
	if vSrc, vErr := a.Store.VectorSource(); vErr == nil && vSrc != "" {
		_, _ = a.ChunkSession(context.Background(), b.ID)
	}
	if err := a.Store.ReplaceFiles(b.ID, fileRows(rel)); err != nil {
		return res, err
	}
	if err := a.Store.ReplaceArtifacts(b.ID, deriveArtifactRows(fullSess, "", filepath.Join(companionDst, "artifacts"))); err != nil {
		return res, err
	}
	uses, offered := primitiveRows(transcript.PrimitivesOf(fullSess))
	if err := a.Store.ReplacePrimitives(b.ID, uses, offered); err != nil {
		return res, err
	}
	if err := a.Store.SetArchive(b.ID, st); err != nil {
		return res, err
	}
	// Always reconcile: an incoming native session can supersede a recovered
	// teleport pull that arrived earlier from another Mac (#15).
	_, _ = a.ReconcileSuperseded()
	res.Project = sum.Project
	res.Action = "archived"
	if row != nil && row.Archived() {
		res.Action = "updated"
	}
	res.Records, res.Bytes = fullSess.Totals.Records, st.Bytes
	return res, nil
}

// ImportFrom imports sessions from another machine's `.sessionkit` archive,
// `.claude` directory, or `.gemini/antigravity` directory into `a` (#15).
func (a *Archive) ImportFrom(srcPath string, opt Options) ([]Result, error) {
	srcPath = filepath.Clean(srcPath)
	st, err := os.Stat(srcPath)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", srcPath)
	}

	// Case 1: another `.sessionkit` home (contains `archive/` or `skit.sqlite`) or an `archive/` folder directly.
	if isDir(filepath.Join(srcPath, "archive")) || isFile(filepath.Join(srcPath, "skit.sqlite")) {
		return a.importFromSkitHome(srcPath, opt)
	}
	if hasZstArchives(srcPath) {
		return a.importFromArchiveDir(srcPath, nil, opt)
	}

	// Case 2: Claude Code directory (`projects/` inside, or `srcPath` itself is `projects/`),
	// or Antigravity appData directory (`brain/` or `conversations/`).
	claudeDir, agDir := "", ""
	switch {
	case isDir(filepath.Join(srcPath, "projects")):
		claudeDir = srcPath
	case isDir(filepath.Join(srcPath, "brain")) || isDir(filepath.Join(srcPath, "conversations")):
		agDir = srcPath
	default:
		// Might be `<claude>/projects` passed directly: synthesize a temporary wrapper view?
		// Better: check if subdirectories hold `<uuid>.jsonl`.
		if hasClaudeProjectDirs(srcPath) {
			return a.importFromProjectsDir(srcPath, opt)
		}
		return nil, fmt.Errorf("%s does not look like a .sessionkit, .claude, or antigravity directory", srcPath)
	}

	rep, err := catalog.InspectAll(claudeDir, agDir, "")
	if err != nil {
		return nil, err
	}
	if opt.OriginHost == "" {
		opt.OriginHost = inferOriginFromPath(srcPath)
	}
	var results []Result
	for _, l := range a.FilterCatalog(rep).Sessions() {
		if l.File.Kind != "main" {
			continue
		}
		r, iErr := a.Ingest(l, opt)
		if iErr != nil {
			r.Action, r.Error = "failed", iErr.Error()
		}
		results = append(results, r)
	}
	return results, nil
}

func (a *Archive) importFromSkitHome(srcHome string, opt Options) ([]Result, error) {
	if anns, err := annotate.All(srcHome); err == nil && len(anns) > 0 {
		_, _ = annotate.Merge(a.Home, anns)
	}
	// If the source skit home has skit.sqlite, open it through Archive.OpenAt so ExportBundle
	// carries origin_host and vectors cleanly.
	if isFile(filepath.Join(srcHome, "skit.sqlite")) {
		srcArch, err := OpenAt(srcHome)
		if err == nil {
			defer srcArch.Close()
			rows, sErr := srcArch.Store.Sessions()
			if sErr == nil {
				var results []Result
				for _, r := range rows {
					if !r.Archived() {
						continue
					}
					b, bErr := srcArch.ExportBundle(r.ID, true)
					if bErr != nil {
						results = append(results, Result{ID: r.ID, Project: r.Project, Action: "failed", Error: bErr.Error()})
						continue
					}
					if opt.OriginHost != "" {
						b.OriginHost = home.NormalizeHost(opt.OriginHost)
					} else if b.OriginHost == "" {
						b.OriginHost = inferOriginFromPath(srcHome)
					}
					res, iErr := a.ImportBundle(b, opt)
					if iErr != nil {
						res.Action, res.Error = "failed", iErr.Error()
					}
					results = append(results, res)
				}
				return results, nil
			}
		}
	}
	return a.importFromArchiveDir(filepath.Join(srcHome, "archive"), nil, opt)
}

func (a *Archive) importFromArchiveDir(archDir string, _ *store.Store, opt Options) ([]Result, error) {
	origin := opt.OriginHost
	if origin == "" {
		origin = inferOriginFromPath(archDir)
	}
	var results []Result
	entries, err := os.ReadDir(archDir)
	if err != nil {
		return nil, err
	}
	importProjectDir := func(harness, projSlug, projPath string) {
		pEntries, rErr := os.ReadDir(projPath)
		if rErr != nil {
			return
		}
		for _, pe := range pEntries {
			if pe.IsDir() || !strings.HasSuffix(pe.Name(), ".jsonl.zst") || strings.Contains(pe.Name(), ".prev-") {
				continue
			}
			id := strings.TrimSuffix(pe.Name(), ".jsonl.zst")
			zstPath := filepath.Join(projPath, pe.Name())
			data, readErr := os.ReadFile(zstPath)
			if readErr != nil {
				results = append(results, Result{ID: id, Project: projSlug, Action: "failed", Error: readErr.Error()})
				continue
			}
			sum := sha256.Sum256(data)
			bundle := &SessionBundle{
				ID:            id,
				Harness:       harness,
				Project:       projSlug,
				OriginHost:    origin,
				KeepsRequests: true,
				ArchiveSHA256: hex.EncodeToString(sum[:]),
				ArchiveZst:    data,
			}
			compDir := filepath.Join(projPath, id)
			if isDir(compDir) {
				_ = filepath.WalkDir(compDir, func(p string, d fs.DirEntry, wErr error) error {
					if wErr != nil || d.IsDir() || strings.Contains(d.Name(), ".prev-") {
						return nil
					}
					if rel, rErr := filepath.Rel(compDir, p); rErr == nil {
						if b, fErr := os.ReadFile(p); fErr == nil {
							bundle.Companions = append(bundle.Companions, CompanionBlob{RelPath: filepath.ToSlash(rel), Data: b})
						}
					}
					return nil
				})
			}
			res, iErr := a.ImportBundle(bundle, opt)
			if iErr != nil {
				res.Action, res.Error = "failed", iErr.Error()
			}
			results = append(results, res)
		}
	}

	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if e.Name() == transcript.HarnessAntigravity {
			agProjects, _ := os.ReadDir(filepath.Join(archDir, e.Name()))
			for _, ap := range agProjects {
				if ap.IsDir() {
					importProjectDir(transcript.HarnessAntigravity, ap.Name(), filepath.Join(archDir, e.Name(), ap.Name()))
				}
			}
			continue
		}
		importProjectDir(transcript.HarnessClaude, e.Name(), filepath.Join(archDir, e.Name()))
	}
	return results, nil
}

func (a *Archive) importFromProjectsDir(projectsDir string, opt Options) ([]Result, error) {
	// Wrap a bare `<claude>/projects` directory via a temporary symlinked root so catalog.InspectDir works unchanged.
	tmpRoot, err := os.MkdirTemp("", "skit-import-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpRoot)
	if err := os.Symlink(projectsDir, filepath.Join(tmpRoot, "projects")); err != nil {
		return nil, err
	}
	rep, err := catalog.InspectDir(tmpRoot)
	if err != nil {
		return nil, err
	}
	if opt.OriginHost == "" {
		opt.OriginHost = inferOriginFromPath(projectsDir)
	}
	var results []Result
	for _, l := range a.FilterCatalog(rep).Sessions() {
		if l.File.Kind != "main" {
			continue
		}
		r, iErr := a.Ingest(l, opt)
		if iErr != nil {
			r.Action, r.Error = "failed", iErr.Error()
		}
		results = append(results, r)
	}
	return results, nil
}

func inferOriginFromPath(p string) string {
	low := strings.ToLower(p)
	switch {
	case strings.Contains(low, "/users/jrv/") || strings.Contains(low, "macbook-air") || strings.Contains(low, "/air"):
		return "air"
	case strings.Contains(low, "/users/juanv/") || strings.Contains(low, "mbp-1"):
		return "mbp-1"
	case strings.Contains(low, "joseph"):
		return "joseph"
	}
	return "imported"
}

func isSafeBundleToken(s string) bool {
	if s == "" || s == "." || s == ".." || strings.ContainsAny(s, `/\`) || strings.Contains(s, "..") {
		return false
	}
	return true
}

func isSafeRelPath(rel string) bool {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, `\`) {
		return false
	}
	clean := filepath.ToSlash(filepath.Clean(rel))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(clean, "/../") {
		return false
	}
	return true
}

func writeFileAtomic(dst string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), filepath.Base(dst)+".*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, dst)
}

func writeCompanionsAtomic(companionDst string, blobs []CompanionBlob) error {
	for _, c := range blobs {
		if !isSafeRelPath(c.RelPath) {
			return fmt.Errorf("unsafe companion path %q", c.RelPath)
		}
		dst := filepath.Join(companionDst, filepath.FromSlash(c.RelPath))
		if existing, err := os.ReadFile(dst); err == nil && bytes.Equal(existing, c.Data) {
			continue
		}
		if err := writeFileAtomic(dst, c.Data); err != nil {
			return err
		}
	}
	return nil
}

func tailHashBytes(raw []byte) string {
	const tailWindow = 64 << 10
	start := max(0, len(raw)-tailWindow)
	sum := sha256.Sum256(raw[start:])
	return hex.EncodeToString(sum[:])
}

func ioReadAllCap(r interface{ Read([]byte) (int, error) }, maxBytes int64) ([]byte, error) {
	var buf bytes.Buffer
	chunk := make([]byte, 64<<10)
	var total int64
	for {
		n, err := r.Read(chunk)
		if n > 0 {
			total += int64(n)
			if total > maxBytes {
				return nil, fmt.Errorf("decompressed stream exceeds %d bytes", maxBytes)
			}
			buf.Write(chunk[:n])
		}
		if err != nil {
			if err.Error() == "EOF" {
				return buf.Bytes(), nil
			}
			return nil, err
		}
	}
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func hasZstArchives(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		sub, _ := os.ReadDir(filepath.Join(dir, e.Name()))
		for _, s := range sub {
			if !s.IsDir() && strings.HasSuffix(s.Name(), ".jsonl.zst") {
				return true
			}
		}
	}
	return false
}

func hasClaudeProjectDirs(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		sub, _ := os.ReadDir(filepath.Join(dir, e.Name()))
		for _, s := range sub {
			if !s.IsDir() && strings.HasSuffix(s.Name(), ".jsonl") {
				return true
			}
		}
	}
	return false
}
