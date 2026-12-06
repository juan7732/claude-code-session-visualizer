package archive

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/store"
	"github.com/juan7732/claude-code-session-visualizer/sessionkit/transcript"
)

// MaxFileText is how much of a file FileNow returns as text.
const MaxFileText = 2 << 20

// FileView is a file some session touched, as it is on disk now, with the
// sessions that touched it. It is what `skit file` prints and GET /v0/file returns.
type FileView struct {
	// Path is where the file is on disk; Asked is the path as it was asked for.
	Path   string `json:"path"`
	Asked  string `json:"asked,omitempty"`
	Exists bool   `json:"exists"`
	// Reason says why there is no text: "deleted", "binary", "directory", "unreadable".
	Reason   string     `json:"reason,omitempty"`
	Bytes    int64      `json:"bytes,omitempty"`
	Modified *time.Time `json:"modified,omitempty"`
	// Text is the file's content, at most MaxFileText of it (Truncated says so).
	Text      string        `json:"text,omitempty"`
	Truncated bool          `json:"truncated,omitempty"`
	Sessions  []FileHistory `json:"sessions"`
}

// FileHistory is one session's dealings with a file.
type FileHistory struct {
	Session string `json:"session"`
	Title   string `json:"title"`
	Project string `json:"project"`
	// Raw is the path as that session wrote it: the key of the file in its relations.
	Raw     string    `json:"raw"`
	Reads   int       `json:"reads"`
	Writes  int       `json:"writes"`
	FirstAt time.Time `json:"first_at"`
	LastAt  time.Time `json:"last_at"`
}

// ErrUntouched is returned for a path no archived session touched.
var ErrUntouched = errors.New("no archived session touched this path")

// ErrUntouchedInSession is returned when a session did not touch the requested path.
var ErrUntouchedInSession = errors.New("this session did not touch this path")

// SessionFile reconstructs per-turn file snapshots and per-write unified diffs
// for a file touched by `r.Session` (#5). Works for both archived and live
// unarchived sessions, consulting archived companion `file-history/` backups
// first, then live `<claude>/file-history/<id>/` backups, then tool calls and
// on-disk text.
func (a *Archive) SessionFile(r Resolved, asked string, turn *int) (transcript.SessionFileView, error) {
	s := r.Session
	if s == nil || strings.TrimSpace(asked) == "" {
		return transcript.SessionFileView{}, ErrUntouchedInSession
	}
	rel := r.Relations()
	cleanAsked := filepath.ToSlash(filepath.Clean(asked))
	var matched *transcript.FileTouched
	for i := range rel.Files {
		f := &rel.Files[i]
		if f.Path == asked || filepath.ToSlash(filepath.Clean(f.Path)) == cleanAsked {
			matched = f
			break
		}
		for _, pl := range f.Places {
			if pl == asked || filepath.ToSlash(filepath.Clean(pl)) == cleanAsked {
				matched = f
				break
			}
		}
		if matched != nil {
			break
		}
	}
	if matched == nil {
		return transcript.SessionFileView{}, ErrUntouchedInSession
	}

	resolvedPath := ""
	if where, err := a.Store.FilePath(s.ID, matched.Path); err == nil && where != "" {
		resolvedPath = where
	}
	if resolvedPath == "" {
		for _, pl := range matched.Places {
			if st, err := os.Stat(pl); err == nil && st.Mode().IsRegular() {
				resolvedPath = pl
				break
			}
		}
		if resolvedPath == "" && len(matched.Places) > 0 {
			resolvedPath = matched.Places[0]
		}
	}

	var backupDirs []string
	var sourcePath string
	if row, err := a.Store.Session(s.ID); err == nil && row != nil {
		if row.Archived() {
			backupDirs = append(backupDirs, filepath.Join(filepath.Dir(row.ArchivePath), s.ID, "file-history"))
		}
		sourcePath = row.SourcePath
	}
	if sourcePath == "" && !strings.HasSuffix(s.Path, ".zst") {
		sourcePath = s.Path
	}
	if liveFH := claudeFileHistoryDir(sourcePath, s.ID); liveFH != "" {
		backupDirs = append(backupDirs, liveFH)
	}

	var diskText *string
	if resolvedPath != "" {
		if st, err := os.Stat(resolvedPath); err == nil && st.Mode().IsRegular() && st.Size() <= MaxFileText {
			if b, rerr := os.ReadFile(resolvedPath); rerr == nil && isText(b, false) {
				str := string(b)
				diskText = &str
			}
		}
	}

	return transcript.BuildSessionFile(s, *matched, resolvedPath, asked, turn, backupDirs, diskText), nil
}

// fileRows is what the index keeps of a session's files: one row per file,
// at the first of its likely places that is on disk now, or at the likeliest
// when none is (the file is gone, or was never where a command seemed to say).
func fileRows(rel *transcript.Relations) []store.FileRow {
	var rows []store.FileRow
	for _, f := range rel.Files {
		if len(f.Places) == 0 || len(f.Touches) == 0 {
			continue
		}
		where := f.Places[0]
		for _, p := range f.Places {
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				where = p
				break
			}
		}
		rows = append(rows, store.FileRow{Path: where, Raw: f.Path, Writes: f.Writes, Reads: len(f.Touches) - f.Writes,
			FirstAt: f.Touches[0].At, LastAt: f.Touches[len(f.Touches)-1].At})
	}
	return rows
}

// FileNow says what a file is now and which sessions touched it. path is
// where the file is on disk, or, with a session's id, the path as that session
// wrote it. withText includes the content.
//
// DECISION: only a file some archived session touched is ever read, so the
// engine does not become a way to read any file by asking the socket.
func (a *Archive) FileNow(path, session string, withText bool) (FileView, error) {
	view := FileView{Path: path, Asked: path, Sessions: []FileHistory{}}
	if session != "" {
		where, err := a.Store.FilePath(session, path)
		if err != nil {
			return view, err
		}
		if where != "" {
			view.Path = where
		}
	}
	touched, err := a.Store.FileSessions(view.Path)
	if err != nil {
		return view, err
	}
	if len(touched) == 0 {
		return view, ErrUntouched
	}
	for _, t := range touched {
		view.Sessions = append(view.Sessions, FileHistory{Session: t.Session, Title: t.Title, Project: t.Project, Raw: t.Raw,
			Reads: t.Reads, Writes: t.Writes, FirstAt: t.FirstAt, LastAt: t.LastAt})
	}
	st, err := os.Stat(view.Path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		view.Reason = "deleted"
		return view, nil
	case err != nil:
		view.Reason = "unreadable"
		return view, nil
	case st.IsDir():
		view.Exists, view.Reason = true, "directory"
		return view, nil
	case !st.Mode().IsRegular():
		view.Exists, view.Reason = true, "unreadable"
		return view, nil
	}
	mod := st.ModTime()
	view.Exists, view.Bytes, view.Modified = true, st.Size(), &mod
	if !withText {
		return view, nil
	}
	f, err := os.Open(view.Path)
	if err != nil {
		view.Reason = "unreadable"
		return view, nil
	}
	defer f.Close()
	buf := make([]byte, MaxFileText+1)
	n, _ := readFull(f, buf)
	if n > MaxFileText {
		n, view.Truncated = MaxFileText, true
	}
	buf = buf[:n]
	if !isText(buf, view.Truncated) {
		view.Reason = "binary"
		return view, nil
	}
	view.Text = string(buf)
	return view, nil
}

func readFull(f *os.File, buf []byte) (int, error) {
	total := 0
	for total < len(buf) {
		n, err := f.Read(buf[total:])
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

// isText: no NUL, and valid UTF-8 (a cut in the middle of a rune at the end of a truncated read is allowed).
func isText(b []byte, truncated bool) bool {
	for _, c := range b {
		if c == 0 {
			return false
		}
	}
	if utf8.Valid(b) {
		return true
	}
	if truncated {
		for cut := 1; cut <= 3 && cut < len(b); cut++ {
			if utf8.Valid(b[:len(b)-cut]) {
				return true
			}
		}
	}
	return false
}

// primitiveRows is what the index keeps of what a session used and was offered.
func primitiveRows(p *transcript.Primitives) ([]store.UseRow, []store.OfferRow) {
	uses := make([]store.UseRow, 0, len(p.Uses))
	for _, u := range p.Uses {
		uses = append(uses, store.UseRow{Kind: u.Kind, Name: u.Name, Day: u.Day, Calls: u.Calls, Errors: u.Errors, ByUser: u.ByUser,
			Seconds: u.Seconds, Tokens: u.OutputTokens, FirstAt: u.FirstAt, LastAt: u.LastAt, Turn: u.Turn, Path: u.Path})
	}
	offered := make([]store.OfferRow, 0, len(p.Offered))
	for _, o := range p.Offered {
		offered = append(offered, store.OfferRow{Kind: o.Kind, Name: o.Name, BuiltIn: o.BuiltIn})
	}
	return uses, offered
}
