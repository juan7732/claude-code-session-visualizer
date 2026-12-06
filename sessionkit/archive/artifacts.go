package archive

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/catalog"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/store"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/transcript"
)

const (
	maxArtifactArchiveBytes = 32 << 20 // 32 MB per deliverable file
	maxArtifactTextBytes    = 2 << 20  // 2 MB text preview cap (matches FileView)
)

// ErrInvalidArtifactName reports a path-traversal or hidden filename request.
var ErrInvalidArtifactName = errors.New("invalid artifact name")

// ArtifactContent is the content of one deliverable returned by
// `GET /v0/sessions/{id}/artifacts/{name}` or `skit artifacts <id> --content <name>`.
type ArtifactContent struct {
	Session         string    `json:"session"`
	Name            string    `json:"name"`
	Kind            string    `json:"kind"`
	MediaType       string    `json:"media_type"`
	Bytes           int64     `json:"bytes"`
	Summary         string    `json:"summary,omitempty"`
	UserFacing      bool      `json:"user_facing"`
	RequestFeedback bool      `json:"request_feedback,omitempty"`
	HasMermaid      bool      `json:"has_mermaid,omitempty"`
	Writes          int       `json:"writes"`
	FirstTurn       int       `json:"first_turn"`
	LastTurn        int       `json:"last_turn"`
	LastAction      int       `json:"last_action"`
	UpdatedAt       time.Time `json:"updated_at"`
	Exists          bool      `json:"exists"`
	Reason          string    `json:"reason,omitempty"` // "deleted" | "binary" | "unreadable"
	Text            string    `json:"text,omitempty"`
	Truncated       bool      `json:"truncated,omitempty"`
}

type artifactCallMeta struct {
	summary         string
	userFacing      bool
	hasUserFacing   bool
	requestFeedback bool
	writes          int
	firstTurn       int
	lastTurn        int
	lastAction      int
	lastAt          time.Time
	inlineContent   string
}

func validArtifactName(name string) bool {
	if name == "" || strings.HasPrefix(name, ".") || name == "." || name == ".." {
		return false
	}
	if strings.ContainsAny(name, `/\`) {
		return false
	}
	return filepath.Base(name) == name
}

func classifyArtifact(name string) (kind, mediaType string) {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".md", ".markdown":
		return "markdown", "text/markdown; charset=utf-8"
	case ".png":
		return "image", "image/png"
	case ".jpg", ".jpeg":
		return "image", "image/jpeg"
	case ".webp":
		return "image", "image/webp"
	case ".gif":
		return "image", "image/gif"
	case ".svg":
		return "image", "image/svg+xml"
	case ".html", ".htm":
		return "html", "text/html; charset=utf-8"
	case ".json", ".jsonl", ".yaml", ".yml", ".toml", ".csv":
		return "data", "application/json"
	case ".txt", ".log":
		return "other", "text/plain; charset=utf-8"
	default:
		return "other", "application/octet-stream"
	}
}

func extractArtifactCallMeta(s *transcript.Session, brainID string) map[string]*artifactCallMeta {
	out := map[string]*artifactCallMeta{}
	needle := "/brain/" + strings.ToLower(brainID) + "/"

	scanCalls := func(calls []*transcript.ToolCall, isMain bool) {
		for _, c := range calls {
			if c.IsError || (c.Name != "write_file" && c.Name != "edit_file") {
				continue
			}
			var in struct {
				Path             string `json:"Path"`
				LowerPath        string `json:"path"`
				Content          string `json:"Content"`
				ArtifactMetadata *struct {
					Summary         string `json:"Summary"`
					UserFacing      *bool  `json:"UserFacing"`
					RequestFeedback *bool  `json:"RequestFeedback"`
				} `json:"ArtifactMetadata"`
			}
			if json.Unmarshal(c.Input, &in) != nil {
				continue
			}
			rawPath := in.Path
			if rawPath == "" {
				rawPath = in.LowerPath
			}
			if rawPath == "" {
				continue
			}
			clean := filepath.ToSlash(filepath.Clean(rawPath))
			idx := strings.Index(strings.ToLower(clean), needle)
			if idx < 0 {
				continue
			}
			rel := clean[idx+len(needle):]
			if !validArtifactName(rel) {
				continue
			}
			m := out[rel]
			if m == nil {
				m = &artifactCallMeta{firstTurn: -1, lastTurn: -1, lastAction: -1, userFacing: true}
				out[rel] = m
			}
			m.writes++
			if isMain {
				if m.firstTurn < 0 {
					m.firstTurn = c.Turn
				}
				m.lastTurn = c.Turn
				m.lastAction = c.Action
			}
			if c.At.After(m.lastAt) {
				m.lastAt = c.At
			}
			if c.Name == "write_file" && in.Content != "" {
				m.inlineContent = in.Content
			}
			if in.ArtifactMetadata != nil {
				if sum := strings.TrimSpace(in.ArtifactMetadata.Summary); sum != "" {
					m.summary = sum
				}
				if in.ArtifactMetadata.UserFacing != nil {
					m.userFacing = *in.ArtifactMetadata.UserFacing
					m.hasUserFacing = true
				}
				if in.ArtifactMetadata.RequestFeedback != nil {
					m.requestFeedback = *in.ArtifactMetadata.RequestFeedback
				}
			}
		}
	}

	scanCalls(s.ToolCalls, true)
	for _, sub := range s.Subagents {
		if sub.Session != nil {
			scanCalls(sub.Session.ToolCalls, false)
		}
	}
	return out
}

func brainDirFromSession(s *transcript.Session, locatedBrainDir string) string {
	if locatedBrainDir != "" {
		return locatedBrainDir
	}
	if s.BrainDir != "" {
		return s.BrainDir
	}
	clean := filepath.Clean(s.Path)
	logsDir := filepath.Dir(clean)
	sysDir := filepath.Dir(logsDir)
	if filepath.Base(logsDir) == "logs" && filepath.Base(sysDir) == ".system_generated" {
		return filepath.Dir(sysDir)
	}
	return ""
}

func collectArtifactRows(l catalog.Located, s *transcript.Session, archivePath string) []store.ArtifactRow {
	if s.Harness != transcript.HarnessAntigravity {
		return nil
	}
	companionArtifactsDir := ""
	if archivePath != "" {
		companionArtifactsDir = filepath.Join(filepath.Dir(archivePath), s.ID, "artifacts")
	}
	return deriveArtifactRows(s, brainDirFromSession(s, l.File.BrainDir), companionArtifactsDir)
}

func deriveArtifactRows(s *transcript.Session, brainDir, archiveArtifactsDir string) []store.ArtifactRow {
	if s.Harness != transcript.HarnessAntigravity {
		return nil
	}
	callMeta := extractArtifactCallMeta(s, s.ID)
	names := map[string]bool{}
	for name := range callMeta {
		names[name] = true
	}
	if brainDir != "" {
		if entries, err := os.ReadDir(brainDir); err == nil {
			for _, e := range entries {
				if !e.IsDir() && validArtifactName(e.Name()) {
					if info, ierr := e.Info(); ierr == nil && info.Mode().IsRegular() {
						names[e.Name()] = true
					}
				}
			}
		}
	}
	if archiveArtifactsDir != "" {
		if entries, err := os.ReadDir(archiveArtifactsDir); err == nil {
			for _, e := range entries {
				if !e.IsDir() && validArtifactName(e.Name()) && !strings.Contains(e.Name(), previousMark) {
					if info, ierr := e.Info(); ierr == nil && info.Mode().IsRegular() {
						names[e.Name()] = true
					}
				}
			}
		}
	}
	if len(names) == 0 {
		return nil
	}

	sorted := make([]string, 0, len(names))
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)

	rows := make([]store.ArtifactRow, 0, len(sorted))
	for _, name := range sorted {
		kind, media := classifyArtifact(name)
		r := store.ArtifactRow{
			Name:       name,
			Kind:       kind,
			MediaType:  media,
			UserFacing: true,
			FirstTurn:  -1,
			LastTurn:   -1,
			LastAction: -1,
		}
		if brainDir != "" {
			src := filepath.Join(brainDir, name)
			if st, err := os.Lstat(src); err == nil && st.Mode().IsRegular() {
				r.SourcePath = src
				r.Bytes = st.Size()
				r.UpdatedAt = st.ModTime().UTC()
			}
		}
		if archiveArtifactsDir != "" {
			arc := filepath.Join(archiveArtifactsDir, name)
			if st, err := os.Lstat(arc); err == nil && st.Mode().IsRegular() {
				r.ArchivePath = arc
				if r.Bytes == 0 {
					r.Bytes = st.Size()
				}
				if r.UpdatedAt.IsZero() {
					r.UpdatedAt = st.ModTime().UTC()
				}
			}
		}
		if m := callMeta[name]; m != nil {
			r.Summary = m.summary
			if m.hasUserFacing {
				r.UserFacing = m.userFacing
			}
			r.RequestFeedback = m.requestFeedback
			r.Writes = m.writes
			r.FirstTurn = m.firstTurn
			r.LastTurn = m.lastTurn
			r.LastAction = m.lastAction
			if r.UpdatedAt.IsZero() && !m.lastAt.IsZero() {
				r.UpdatedAt = m.lastAt.UTC()
			}
			if r.Bytes == 0 && m.inlineContent != "" {
				r.Bytes = int64(len(m.inlineContent))
			}
		}
		if r.UpdatedAt.IsZero() {
			r.UpdatedAt = s.LastAt.UTC()
		}
		if kind == "markdown" {
			if data := readArtifactPreviewBytes(r.SourcePath, r.ArchivePath, callMeta[name], 256<<10); len(data) > 0 {
				r.HasMermaid = bytes.Contains(data, []byte("```mermaid"))
			}
		}
		rows = append(rows, r)
	}
	return rows
}

func readArtifactPreviewBytes(sourcePath, archivePath string, m *artifactCallMeta, limit int64) []byte {
	for _, p := range []string{sourcePath, archivePath} {
		if p == "" {
			continue
		}
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		buf := make([]byte, min(limit, maxArtifactTextBytes))
		n, _ := f.Read(buf)
		f.Close()
		if n > 0 {
			return buf[:n]
		}
	}
	if m != nil && m.inlineContent != "" {
		b := []byte(m.inlineContent)
		if int64(len(b)) > limit {
			return b[:limit]
		}
		return b
	}
	return nil
}

// SessionArtifacts lists the deliverables of a resolved session (live on disk or archived).
func (a *Archive) SessionArtifacts(r Resolved) []store.ArtifactItem {
	s := r.Session
	if s == nil || s.Harness != transcript.HarnessAntigravity {
		return []store.ArtifactItem{}
	}
	var archiveArtifactsDir string
	if row, err := a.Store.Session(s.ID); err == nil && row != nil && row.Archived() {
		archiveArtifactsDir = filepath.Join(filepath.Dir(row.ArchivePath), s.ID, "artifacts")
	}
	rows := deriveArtifactRows(s, brainDirFromSession(s, ""), archiveArtifactsDir)
	title := s.DisplayTitle()
	out := make([]store.ArtifactItem, 0, len(rows))
	for _, ar := range rows {
		out = append(out, store.ArtifactItem{
			Session:         s.ID,
			Harness:         s.Harness,
			Project:         r.Project,
			SessionTitle:    title,
			Name:            ar.Name,
			Kind:            ar.Kind,
			MediaType:       ar.MediaType,
			SourcePath:      ar.SourcePath,
			ArchivePath:     ar.ArchivePath,
			Bytes:           ar.Bytes,
			Summary:         ar.Summary,
			UserFacing:      ar.UserFacing,
			RequestFeedback: ar.RequestFeedback,
			HasMermaid:      ar.HasMermaid,
			Writes:          ar.Writes,
			FirstTurn:       ar.FirstTurn,
			LastTurn:        ar.LastTurn,
			LastAction:      ar.LastAction,
			UpdatedAt:       ar.UpdatedAt,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Artifacts lists deliverables across archived sessions AND any live unarchived
// Antigravity sessions on disk, newest first.
func (a *Archive) Artifacts(rep *catalog.Report, f store.ArtifactFilter) ([]store.ArtifactItem, error) {
	rep = a.FilterCatalog(rep)
	indexed, err := a.Store.Artifacts(f)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, it := range indexed {
		seen[it.Session+"\x00"+it.Name] = true
	}
	if rep != nil {
		matchFilter := func(it store.ArtifactItem) bool {
			if f.Session != "" && it.Session != f.Session && !strings.HasPrefix(it.Session, f.Session) {
				return false
			}
			if f.Project != "" && !strings.Contains(strings.ToLower(it.Project), strings.ToLower(f.Project)) {
				return false
			}
			if f.Kind != "" && it.Kind != f.Kind {
				return false
			}
			if q := strings.ToLower(strings.TrimSpace(f.Query)); q != "" {
				if !strings.Contains(strings.ToLower(it.Name), q) &&
					!strings.Contains(strings.ToLower(it.Summary), q) &&
					!strings.Contains(strings.ToLower(it.SessionTitle), q) {
					return false
				}
			}
			return true
		}
		for _, l := range rep.Sessions() {
			if l.File.Kind != "main" || l.File.Harness != transcript.HarnessAntigravity {
				continue
			}
			if f.Session != "" && l.File.ID != f.Session && !strings.HasPrefix(l.File.ID, f.Session) {
				continue
			}
			if f.Project != "" && !strings.Contains(strings.ToLower(l.Project.Slug), strings.ToLower(f.Project)) {
				continue
			}
			// If already indexed at the current schema and fingerprint, indexed rows are authoritative.
			if row, rerr := a.Store.Session(l.File.ID); rerr == nil && row != nil && row.Archived() && row.Schema == store.IndexedVersion && row.ArchivedFP == sourceFingerprint(l) {
				continue
			}
			loaded, lerr := a.loadSource(l, false)
			if lerr != nil {
				continue
			}
			for _, it := range a.SessionArtifacts(loaded) {
				key := it.Session + "\x00" + it.Name
				if seen[key] || !matchFilter(it) {
					continue
				}
				seen[key] = true
				indexed = append(indexed, it)
			}
		}
	}
	sort.SliceStable(indexed, func(i, j int) bool {
		if !indexed[i].UpdatedAt.Equal(indexed[j].UpdatedAt) {
			return indexed[i].UpdatedAt.After(indexed[j].UpdatedAt)
		}
		if indexed[i].Session != indexed[j].Session {
			return indexed[i].Session < indexed[j].Session
		}
		return indexed[i].Name < indexed[j].Name
	})
	if indexed == nil {
		indexed = []store.ArtifactItem{}
	}
	return indexed, nil
}

// ReadArtifact reads one deliverable's metadata and text/bytes for `r` (preferring
// the live `brain/<id>/<name>` copy when still on disk, falling back to the
// archived `<companionDir>/artifacts/<name>` mirror, then inline `write_file` content).
func (a *Archive) ReadArtifact(r Resolved, name string) (content ArtifactContent, rawBytes []byte, err error) {
	if !validArtifactName(name) {
		return content, nil, fmt.Errorf("%w: %q", ErrInvalidArtifactName, name)
	}
	items := a.SessionArtifacts(r)
	var found *store.ArtifactItem
	for i := range items {
		if items[i].Name == name {
			found = &items[i]
			break
		}
	}
	if found == nil {
		return content, nil, fmt.Errorf("no artifact %q in session %s", name, r.Session.ID)
	}
	content = ArtifactContent{
		Session:         found.Session,
		Name:            found.Name,
		Kind:            found.Kind,
		MediaType:       found.MediaType,
		Bytes:           found.Bytes,
		Summary:         found.Summary,
		UserFacing:      found.UserFacing,
		RequestFeedback: found.RequestFeedback,
		HasMermaid:      found.HasMermaid,
		Writes:          found.Writes,
		FirstTurn:       found.FirstTurn,
		LastTurn:        found.LastTurn,
		LastAction:      found.LastAction,
		UpdatedAt:       found.UpdatedAt,
	}

	for _, candidate := range []string{found.SourcePath, found.ArchivePath} {
		if candidate == "" {
			continue
		}
		b, rerr := os.ReadFile(candidate)
		if rerr != nil {
			continue
		}
		rawBytes = b
		content.Exists = true
		content.Bytes = int64(len(b))
		break
	}
	if !content.Exists {
		callMeta := extractArtifactCallMeta(r.Session, r.Session.ID)
		if m := callMeta[name]; m != nil && m.inlineContent != "" {
			rawBytes = []byte(m.inlineContent)
			content.Exists = true
			content.Bytes = int64(len(rawBytes))
		}
	}
	if !content.Exists {
		content.Reason = "deleted"
		return content, nil, nil
	}
	if content.Kind == "image" && !strings.HasSuffix(strings.ToLower(name), ".svg") {
		content.Reason = "binary"
		return content, rawBytes, nil
	}
	if !utf8.Valid(rawBytes) || bytes.IndexByte(rawBytes, 0) >= 0 {
		content.Reason = "binary"
		return content, rawBytes, nil
	}
	if len(rawBytes) > maxArtifactTextBytes {
		cut := maxArtifactTextBytes
		for cut > 0 && rawBytes[cut]&0xC0 == 0x80 {
			cut--
		}
		content.Text = string(rawBytes[:cut])
		content.Truncated = true
	} else {
		content.Text = string(rawBytes)
	}
	return content, rawBytes, nil
}
