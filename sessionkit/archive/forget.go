package archive

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/annotate"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/catalog"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/home"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/store"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/transcript"
)

// ForgottenPath is the tombstone list inside a skit home: session IDs the human
// explicitly deleted from the archive (`skit forget`). Keeping it beside
// annotations.json rather than inside skit.sqlite means rebuilding the SQLite
// index never silently re-ingests a forgotten transcript that still sits in
// ~/.claude or ~/.gemini/antigravity.
func ForgottenPath(dir string) string { return filepath.Join(dir, "forgotten.json") }

// ForgottenSet returns the set of forgotten session IDs for this archive.
func (a *Archive) ForgottenSet() map[string]bool {
	m, err := readForgotten(a.Home)
	if err != nil || len(m) == 0 {
		return nil
	}
	out := make(map[string]bool, len(m))
	for id := range m {
		out[id] = true
	}
	return out
}

// ForgottenMap returns forgotten session IDs with the UTC timestamp each was
// forgotten, for tombstone propagation across synced devices (ADR 0013).
func (a *Archive) ForgottenMap() map[string]time.Time {
	m, err := readForgotten(a.Home)
	if err != nil || len(m) == 0 {
		return map[string]time.Time{}
	}
	return m
}

// ApplyRemoteForgotten applies tombstones from a synced peer: any session not
// re-archived after `forgottenAt` is purged locally and recorded in
// `forgotten.json` (#15 / ADR 0013).
func (a *Archive) ApplyRemoteForgotten(incoming map[string]time.Time) (int, error) {
	if len(incoming) == 0 {
		return 0, nil
	}
	applied := 0
	for id, at := range incoming {
		if id == "" || at.IsZero() || !isSafeBundleToken(id) {
			continue
		}
		if a.IsForgotten(id) {
			continue
		}
		row, _ := a.Store.Session(id)
		if row != nil && !row.ArchivedAt.IsZero() && row.ArchivedAt.After(at) {
			// Explicitly unforgotten and re-archived more recently than the tombstone.
			continue
		}
		if row != nil {
			if _, err := a.Forget(&catalog.Report{}, id); err == nil {
				applied++
				continue
			}
		}
		if err := setForgottenAt(a.Home, id, at); err == nil {
			applied++
		}
	}
	return applied, nil
}

func setForgottenAt(dir, id string, at time.Time) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	unlock, err := lockForgotten(dir)
	if err != nil {
		return err
	}
	defer unlock()
	all, err := readForgotten(dir)
	if err != nil {
		return err
	}
	if all == nil {
		all = map[string]time.Time{}
	}
	if cur, ok := all[id]; ok && !at.After(cur) {
		return nil
	}
	all[id] = at.UTC()
	b, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(ForgottenPath(dir), append(b, '\n'))
}

// IsForgotten reports whether id has been forgotten.
func (a *Archive) IsForgotten(id string) bool {
	if id == "" {
		return false
	}
	m, err := readForgotten(a.Home)
	return err == nil && !m[id].IsZero()
}

// FilterCatalog returns rep with any forgotten sessions omitted.
func (a *Archive) FilterCatalog(rep *catalog.Report) *catalog.Report {
	if a == nil || rep == nil {
		return rep
	}
	return rep.Without(a.ForgottenSet())
}

// ForgetPlan describes everything Forget will remove for one session.
type ForgetPlan struct {
	ID               string   `json:"id"`
	Harness          string   `json:"harness,omitempty"`
	Project          string   `json:"project,omitempty"`
	Title            string   `json:"title,omitempty"`
	SourcePath       string   `json:"source_path,omitempty"`
	SourceExists     bool     `json:"source_exists"`
	ArchiveFiles     []string `json:"archive_files"`
	ArchiveBytes     int64    `json:"archive_bytes"`
	Indexed          bool     `json:"indexed"`
	Annotated        bool     `json:"annotated"`
	AlreadyForgotten bool     `json:"already_forgotten,omitempty"`
}

// ForgetResult reports what Forget removed.
type ForgetResult struct {
	ID                string `json:"id"`
	Harness           string `json:"harness,omitempty"`
	Project           string `json:"project,omitempty"`
	Title             string `json:"title,omitempty"`
	RemovedFiles      int    `json:"removed_files"`
	RemovedBytes      int64  `json:"removed_bytes"`
	RemovedIndex      bool   `json:"removed_index"`
	PrunedVectors     int    `json:"pruned_vectors"`
	RemovedAnnotation bool   `json:"removed_annotation"`
	SourceExists      bool   `json:"source_exists"`
	Forgotten         bool   `json:"forgotten"`
}

// PlanForget resolves query (an ID or unique prefix) against both the live
// catalog and the index, and lists every archive file, index entry, and
// annotation that Forget will delete.
func (a *Archive) PlanForget(rep *catalog.Report, query string) (ForgetPlan, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return ForgetPlan{}, &NotFoundError{Query: query}
	}

	candidates := map[string]*ForgetPlan{}
	if rep != nil {
		for _, l := range rep.Sessions() {
			if l.File.Kind != "main" {
				continue
			}
			if l.File.ID == q || strings.HasPrefix(strings.ToLower(l.File.ID), strings.ToLower(q)) {
				h := l.File.Harness
				if h == "" {
					h = transcript.HarnessClaude
				}
				candidates[l.File.ID] = &ForgetPlan{
					ID:           l.File.ID,
					Harness:      h,
					Project:      l.Project.Slug,
					Title:        l.File.Title,
					SourcePath:   l.File.Path,
					SourceExists: true,
				}
			}
		}
	}

	rows, err := a.Store.SessionsByPrefix(q)
	if err != nil {
		return ForgetPlan{}, err
	}
	var rowByID = map[string]store.SessionRow{}
	for _, r := range rows {
		rowByID[r.ID] = r
		fp, ok := candidates[r.ID]
		if !ok {
			_, srcErr := os.Stat(r.SourcePath)
			h := r.Harness
			if h == "" {
				h = transcript.HarnessClaude
			}
			fp = &ForgetPlan{
				ID:           r.ID,
				Harness:      h,
				Project:      r.Project,
				Title:        r.Title,
				SourcePath:   r.SourcePath,
				SourceExists: srcErr == nil && r.SourcePath != "",
			}
			candidates[r.ID] = fp
		} else {
			if fp.Title == "" {
				fp.Title = r.Title
			}
			if fp.Project == "" {
				fp.Project = r.Project
			}
		}
		fp.Indexed = true
	}

	if len(candidates) == 0 {
		return ForgetPlan{}, &NotFoundError{Query: query}
	}
	if len(candidates) > 1 {
		if exact, ok := candidates[q]; ok {
			candidates = map[string]*ForgetPlan{q: exact}
		} else {
			return ForgetPlan{}, fmt.Errorf("%q matches %d sessions; give a longer id prefix", query, len(candidates))
		}
	}

	var plan ForgetPlan
	for _, v := range candidates {
		plan = *v
	}

	files, bytes := a.findArchiveArtifacts(plan.ID, rowByID[plan.ID])
	plan.ArchiveFiles = files
	plan.ArchiveBytes = bytes
	if ann, aerr := annotate.All(a.Home); aerr == nil {
		_, plan.Annotated = ann[plan.ID]
	}
	plan.AlreadyForgotten = a.IsForgotten(plan.ID)
	if plan.ArchiveFiles == nil {
		plan.ArchiveFiles = []string{}
	}
	return plan, nil
}

// Forget deletes one session from the archive, the SQLite index (rebuilding FTS
// and VACUUMing freed pages), the vector store, annotations.json, and the
// in-memory cache, and records its ID in forgotten.json so live transcripts on
// disk are not re-archived by background sweeps (issue #14).
func (a *Archive) Forget(rep *catalog.Report, query string) (ForgetResult, error) {
	if err := os.MkdirAll(a.Home, 0o700); err != nil {
		return ForgetResult{}, err
	}
	unlock, err := a.lock()
	if err != nil {
		return ForgetResult{}, err
	}
	defer unlock()

	plan, err := a.PlanForget(rep, query)
	if err != nil {
		return ForgetResult{}, err
	}

	if err := writeForgotten(a.Home, plan.ID, true); err != nil {
		return ForgetResult{}, err
	}

	removedFiles := 0
	var removedBytes int64
	// Remove regular files first, then empty companion/project directories.
	dirs := map[string]bool{}
	for _, p := range plan.ArchiveFiles {
		if st, serr := os.Lstat(p); serr == nil && !st.IsDir() {
			removedBytes += st.Size()
			if os.Remove(p) == nil {
				removedFiles++
			}
			dirs[filepath.Dir(p)] = true
		}
	}
	// Remove any companion directories named <id> (and any <id>.* directories) under archive/.
	for _, d := range a.findCompanionDirs(plan.ID) {
		_ = os.RemoveAll(d)
		dirs[filepath.Dir(d)] = true
	}
	// Best-effort tidy of empty parent directories inside <home>/archive.
	archRoot := filepath.Clean(home.ArchiveDir(a.Home))
	for d := range dirs {
		for cur := filepath.Clean(d); strings.HasPrefix(cur, archRoot) && cur != archRoot; cur = filepath.Dir(cur) {
			if os.Remove(cur) != nil {
				break
			}
		}
	}

	deletedIdx, prunedVecs, err := a.Store.DeleteSession(plan.ID)
	if err != nil {
		return ForgetResult{}, err
	}
	removedAnn, err := annotate.Delete(a.Home, plan.ID)
	if err != nil {
		return ForgetResult{}, err
	}
	a.EvictCache(plan.ID)

	return ForgetResult{
		ID:                plan.ID,
		Harness:           plan.Harness,
		Project:           plan.Project,
		Title:             plan.Title,
		RemovedFiles:      removedFiles,
		RemovedBytes:      removedBytes,
		RemovedIndex:      deletedIdx,
		PrunedVectors:     prunedVecs,
		RemovedAnnotation: removedAnn,
		SourceExists:      plan.SourceExists,
		Forgotten:         true,
	}, nil
}

// Unforget removes id from forgotten.json so an explicit `skit archive --unforget <id>`
// can archive a live transcript again.
func (a *Archive) Unforget(id string) error {
	return writeForgotten(a.Home, id, false)
}

func (a *Archive) findArchiveArtifacts(id string, row store.SessionRow) ([]string, int64) {
	seen := map[string]bool{}
	var files []string
	var total int64
	addFile := func(p string) {
		clean := filepath.Clean(p)
		if seen[clean] {
			return
		}
		st, err := os.Lstat(clean)
		if err != nil {
			return
		}
		if st.IsDir() {
			_ = filepath.WalkDir(clean, func(wp string, d fs.DirEntry, werr error) error {
				if werr != nil || d.IsDir() {
					return nil
				}
				wclean := filepath.Clean(wp)
				if !seen[wclean] {
					seen[wclean] = true
					files = append(files, wclean)
					if info, ierr := d.Info(); ierr == nil {
						total += info.Size()
					}
				}
				return nil
			})
			return
		}
		seen[clean] = true
		files = append(files, clean)
		total += st.Size()
	}

	if row.ArchivePath != "" {
		addFile(row.ArchivePath)
		for _, prev := range Previous(row.ArchivePath) {
			addFile(prev)
		}
		addFile(filepath.Join(filepath.Dir(row.ArchivePath), id))
	}

	archRoot := home.ArchiveDir(a.Home)
	_ = filepath.WalkDir(archRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		base := filepath.Base(p)
		if d.IsDir() {
			if base == id || strings.HasPrefix(base, id+".prev-") {
				addFile(p)
				return filepath.SkipDir
			}
			return nil
		}
		if base == id+".jsonl.zst" || strings.HasPrefix(base, id+".jsonl.zst.prev-") {
			addFile(p)
		}
		return nil
	})
	sort.Strings(files)
	return files, total
}

func (a *Archive) findCompanionDirs(id string) []string {
	var dirs []string
	archRoot := home.ArchiveDir(a.Home)
	_ = filepath.WalkDir(archRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		base := filepath.Base(p)
		if base == id || strings.HasPrefix(base, id+".prev-") {
			dirs = append(dirs, p)
			return filepath.SkipDir
		}
		return nil
	})
	return dirs
}

func lockForgotten(dir string) (func(), error) {
	f, err := os.OpenFile(ForgottenPath(dir)+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}

func readForgotten(dir string) (map[string]time.Time, error) {
	b, err := os.ReadFile(ForgottenPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out map[string]time.Time
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func writeForgotten(dir, id string, add bool) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	unlock, err := lockForgotten(dir)
	if err != nil {
		return err
	}
	defer unlock()
	all, err := readForgotten(dir)
	if err != nil {
		return err
	}
	if all == nil {
		all = map[string]time.Time{}
	}
	if add {
		all[id] = time.Now().UTC()
	} else {
		delete(all, id)
	}
	if len(all) == 0 {
		err := os.Remove(ForgottenPath(dir))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	b, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "forgotten.json.*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(b, '\n')); err != nil {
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
	return os.Rename(tmp.Name(), ForgottenPath(dir))
}
