package transcript

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	maxSnapshotTextBytes = 2 << 20   // 2 MiB per reconstructed snapshot (matches archive.MaxFileText)
	maxUnifiedDiffBytes  = 128 << 10 // 128 KiB per unified diff card
	maxDiffMatrixCells   = 400_000   // exact LCS bound on changed interior lines
)

// SessionFileView reconstructs one touched file across a session's turns and
// writes: per-turn snapshots and per-write unified diffs (`issue #5`).
type SessionFileView struct {
	Session   string             `json:"session"`
	Path      string             `json:"path"`
	Asked     string             `json:"asked,omitempty"`
	Raw       string             `json:"raw"`
	Turn      *int               `json:"turn,omitempty"`
	Snapshots []FileTurnSnapshot `json:"snapshots"`
	Touches   []FileTouchDiff    `json:"touches"`
	AtTurn    *FileTurnSnapshot  `json:"at_turn,omitempty"`
}

// FileTurnSnapshot is the reconstructed content of a file at the end of one turn.
type FileTurnSnapshot struct {
	Turn      int    `json:"turn"`
	Action    int    `json:"action"`
	Source    string `json:"source"` // "file_history" | "transcript" | "reconstructed"
	Exists    bool   `json:"exists"`
	Bytes     int    `json:"bytes"`
	Text      string `json:"text,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

// FileTouchDiff augments a FileTouch with per-write unified diff metadata and
// whether a snapshot is available at its turn.
type FileTouchDiff struct {
	FileTouch
	Source       string `json:"source,omitempty"` // "file_history" | "transcript" | "reconstructed" | "tool_input"
	LinesAdded   int    `json:"lines_added,omitempty"`
	LinesRemoved int    `json:"lines_removed,omitempty"`
	Diff         string `json:"diff,omitempty"`
	HasSnapshot  bool   `json:"has_snapshot,omitempty"`
}

type fileBackupCheckpoint struct {
	line       int
	backupFile string // "" means tracked before creation (file did not exist yet)
}

type editReplacement struct {
	oldStr     string
	newStr     string
	replaceAll bool
}

var (
	claudeReadLineRe = regexp.MustCompile(`^\s*\d+[→\t]`)
	agReadHeaderRe   = regexp.MustCompile(`^Showing lines (\d+)-(\d+) of (\d+)\r?\n`)
	agReadLineRe     = regexp.MustCompile(`^\d+: ?`)
)

// BuildSessionFile reconstructs per-write unified diffs and per-turn snapshots
// for file `f` in session `s`. `backupDirs` lists directories holding Claude
// Code `<hash>@vN` backups (archived companion `file-history/` first, live
// `<claude>/file-history/<id>/` second). `diskText`, when non-nil, is the file's
// current text on disk for backward reconstruction when no earlier baseline
// exists in `file-history` or the transcript.
func BuildSessionFile(s *Session, f FileTouched, resolvedPath string, asked string, turn *int, backupDirs []string, diskText *string) SessionFileView {
	canonical := resolvedPath
	if canonical == "" {
		if len(f.Places) > 0 {
			canonical = f.Places[0]
		} else {
			canonical = f.Path
		}
	}
	view := SessionFileView{
		Session:   s.ID,
		Path:      canonical,
		Asked:     asked,
		Raw:       f.Path,
		Turn:      turn,
		Snapshots: []FileTurnSnapshot{},
		Touches:   make([]FileTouchDiff, 0, len(f.Touches)),
	}
	if s == nil {
		return view
	}

	callsByID := make(map[string]*ToolCall, len(s.ToolCalls))
	for _, c := range s.ToolCalls {
		callsByID[c.ID] = c
	}

	checkpoints := extractFileCheckpoints(s, f, canonical)
	readBackup := func(name string) (string, bool) {
		if name == "" || strings.ContainsAny(name, `/\`) || name == "." || name == ".." {
			return "", false
		}
		for _, dir := range backupDirs {
			if dir == "" {
				continue
			}
			b, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil || !validTextBytes(b) {
				continue
			}
			return string(b), true
		}
		return "", false
	}

	var (
		currentText string
		known       bool
		exists      bool
		stateSource string
		cpCursor    int
	)

	applyCheckpointsBefore := func(line int) {
		for cpCursor < len(checkpoints) && (line < 0 || checkpoints[cpCursor].line <= line) {
			cp := checkpoints[cpCursor]
			cpCursor++
			if cp.backupFile == "" {
				if !known {
					currentText, known, exists, stateSource = "", true, false, "file_history"
				}
				continue
			}
			if txt, ok := readBackup(cp.backupFile); ok {
				currentText, known, exists, stateSource = txt, true, true, "file_history"
			}
		}
	}

	// If neither file-history nor an initial Read/Write sets a baseline before an
	// Edit, check whether rewinding all non-error edits from diskText yields a
	// clean starting file.
	if len(checkpoints) == 0 && diskText != nil {
		if base, ok := tryReconstructBaselineFromDisk(f.Touches, callsByID, *diskText); ok {
			currentText, known, exists, stateSource = base, true, true, "reconstructed"
		}
	}

	shortName := filepath.ToSlash(f.Path)
	if strings.HasPrefix(shortName, "/") {
		parts := strings.Split(strings.TrimPrefix(shortName, "/"), "/")
		if len(parts) > 3 {
			shortName = strings.Join(parts[len(parts)-3:], "/")
		}
	}

	snapshotsByTurn := map[int]FileTurnSnapshot{}
	recordSnapshot := func(turnIdx, actionIdx int) {
		if !known || turnIdx < 0 {
			return
		}
		txt, trunc := capSnapshotText(currentText)
		snapshotsByTurn[turnIdx] = FileTurnSnapshot{
			Turn:      turnIdx,
			Action:    actionIdx,
			Source:    stateSource,
			Exists:    exists,
			Bytes:     len(currentText),
			Text:      txt,
			Truncated: trunc,
		}
	}

	for _, t := range f.Touches {
		td := FileTouchDiff{FileTouch: t}
		call := callsByID[t.ToolID]
		line := -1
		if call != nil && call.Action >= 0 && call.Action < len(s.Actions) && len(s.Actions[call.Action].Records) > 0 {
			line = s.Actions[call.Action].Records[0].Line
		}
		applyCheckpointsBefore(line)

		if call != nil && !call.IsError {
			switch {
			case t.Mode == "read":
				if !known {
					if fullTxt, ok := extractFullReadText(call); ok {
						currentText, known, exists, stateSource = fullTxt, true, true, "transcript"
					}
				}
			case call.Name == "Write" || call.Name == "write_file":
				if content, isAppend, ok := extractWriteText(call); ok {
					before := ""
					existedBefore := known && exists
					if existedBefore {
						before = currentText
					}
					after := content
					if isAppend && existedBefore {
						after = before + content
					}
					diffSrc := "transcript"
					if stateSource == "file_history" {
						diffSrc = "file_history"
					}
					diff, added, removed := UnifiedDiff(shortName, before, after, existedBefore, true)
					td.Source = diffSrc
					td.LinesAdded = added
					td.LinesRemoved = removed
					td.Diff = diff

					currentText = after
					known = true
					exists = true
					if stateSource == "" {
						stateSource = "transcript"
					}
				}
			case call.Name == "Edit" || call.Name == "MultiEdit" || call.Name == "edit_file" ||
				call.Name == "replace_file_content" || call.Name == "multi_replace_file_content":
				edits := extractEdits(call)
				if len(edits) > 0 {
					if known && exists {
						if after, ok := applyEdits(currentText, edits); ok {
							diffSrc := stateSource
							if diffSrc == "" || diffSrc == "transcript" {
								diffSrc = "reconstructed"
							}
							diff, added, removed := UnifiedDiff(shortName, currentText, after, true, true)
							td.Source = diffSrc
							td.LinesAdded = added
							td.LinesRemoved = removed
							td.Diff = diff
							currentText = after
							if stateSource != "file_history" {
								stateSource = "reconstructed"
							}
						}
					}
					if td.Diff == "" {
						// Fallback: build unified diff directly from the tool's old -> new hunks.
						diff, added, removed := editsFallbackDiff(shortName, edits)
						td.Source = "tool_input"
						td.LinesAdded = added
						td.LinesRemoved = removed
						td.Diff = diff
					}
				}
			}
		}

		recordSnapshot(t.Turn, t.Action)
		view.Touches = append(view.Touches, td)
	}

	// Drain any trailing file-history checkpoints recorded at the end of the session.
	if len(checkpoints) > cpCursor {
		lastTurn := 0
		lastAction := -1
		if len(s.Turns) > 0 {
			lastTurn = s.Turns[len(s.Turns)-1].Index
		}
		if len(s.Actions) > 0 {
			lastAction = s.Actions[len(s.Actions)-1].Index
		}
		applyCheckpointsBefore(-1)
		if _, has := snapshotsByTurn[lastTurn]; !has {
			recordSnapshot(lastTurn, lastAction)
		}
	}

	for turnIdx := 0; turnIdx < len(s.Turns); turnIdx++ {
		if snap, ok := snapshotsByTurn[turnIdx]; ok {
			view.Snapshots = append(view.Snapshots, snap)
		}
	}
	// Also include snapshots on turns beyond len(s.Turns) if any synthetic test built f.Touches directly.
	for k, snap := range snapshotsByTurn {
		if k >= len(s.Turns) {
			view.Snapshots = append(view.Snapshots, snap)
		}
	}
	for i := range view.Touches {
		if _, ok := snapshotsByTurn[view.Touches[i].Turn]; ok {
			view.Touches[i].HasSnapshot = true
		}
	}

	if turn != nil {
		view.AtTurn = snapshotAtOrBefore(view.Snapshots, *turn)
	}
	return view
}

func snapshotAtOrBefore(snaps []FileTurnSnapshot, targetTurn int) *FileTurnSnapshot {
	var best *FileTurnSnapshot
	for i := range snaps {
		if snaps[i].Turn <= targetTurn {
			cp := snaps[i]
			best = &cp
		}
	}
	return best
}

func extractFileCheckpoints(s *Session, f FileTouched, canonical string) []fileBackupCheckpoint {
	candidates := map[string]bool{}
	addCandidate := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		candidates[p] = true
		candidates[filepath.ToSlash(filepath.Clean(p))] = true
		if strings.HasPrefix(p, "/") {
			candidates[pathClean(p)] = true
		}
	}
	addCandidate(f.Path)
	addCandidate(canonical)
	for _, pl := range f.Places {
		addCandidate(pl)
	}

	matchesTarget := func(tracked string) bool {
		if tracked == "" {
			return false
		}
		clean := filepath.ToSlash(filepath.Clean(tracked))
		if candidates[tracked] || candidates[clean] {
			return true
		}
		if strings.HasPrefix(tracked, "/") && candidates[pathClean(tracked)] {
			return true
		}
		// A relative tracked path (`sessionkit/store/store.go`) matches a candidate ending in `/sessionkit/store/store.go`.
		if !strings.HasPrefix(clean, "/") {
			suffix := "/" + strings.TrimPrefix(clean, "./")
			for c := range candidates {
				if strings.HasSuffix(c, suffix) {
					return true
				}
			}
		}
		return false
	}

	var out []fileBackupCheckpoint
	lastHash := ""
	rememberHash := func(backupFile string) {
		if at := strings.IndexByte(backupFile, '@'); at > 0 {
			lastHash = backupFile[:at]
		}
	}

	for _, r := range s.Records {
		switch r.Type {
		case "file-history-snapshot":
			var env struct {
				TrackedFileBackups map[string]json.RawMessage `json:"trackedFileBackups"`
				Snapshot           struct {
					TrackedFileBackups map[string]json.RawMessage `json:"trackedFileBackups"`
				} `json:"snapshot"`
			}
			if r.Decode(&env) != nil {
				continue
			}
			m := env.Snapshot.TrackedFileBackups
			if len(m) == 0 {
				m = env.TrackedFileBackups
			}
			for pathKey, raw := range m {
				if !matchesTarget(pathKey) {
					continue
				}
				name, knownEntry := parseBackupValue(raw, lastHash)
				if knownEntry {
					rememberHash(name)
					out = append(out, fileBackupCheckpoint{line: r.Line, backupFile: name})
				}
			}
		case "file-history-delta":
			var env struct {
				TrackingPath string          `json:"trackingPath"`
				Path         string          `json:"path"`
				Backup       json.RawMessage `json:"backup"`
			}
			if r.Decode(&env) != nil {
				continue
			}
			tp := firstNonEmpty(env.TrackingPath, env.Path)
			if !matchesTarget(tp) {
				continue
			}
			name, knownEntry := parseBackupValue(env.Backup, lastHash)
			if knownEntry {
				rememberHash(name)
				out = append(out, fileBackupCheckpoint{line: r.Line, backupFile: name})
			}
		}
	}
	return out
}

func parseBackupValue(raw json.RawMessage, fallbackHash string) (backupName string, ok bool) {
	raw = trimSpace(raw)
	if len(raw) == 0 {
		return "", false
	}
	if string(raw) == "null" {
		return "", true
	}
	if raw[0] == '"' {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return s, true
		}
		return "", false
	}
	var obj struct {
		BackupFileName *string `json:"backupFileName"`
		Hash           string  `json:"hash"`
		Version        int     `json:"version"`
	}
	if json.Unmarshal(raw, &obj) != nil {
		return "", false
	}
	if obj.BackupFileName != nil {
		return *obj.BackupFileName, true
	}
	h := firstNonEmpty(obj.Hash, fallbackHash)
	if h != "" && obj.Version > 0 {
		return fmt.Sprintf("%s@v%d", h, obj.Version), true
	}
	return "", false
}

func extractWriteText(c *ToolCall) (content string, isAppend bool, ok bool) {
	var in struct {
		Content   *string `json:"content"`
		Cap       *string `json:"Content"`
		Append    bool    `json:"Append"`
		LowAppend bool    `json:"append"`
	}
	if json.Unmarshal(c.Input, &in) != nil {
		return "", false, false
	}
	if in.Content != nil {
		return *in.Content, in.Append || in.LowAppend, true
	}
	if in.Cap != nil {
		return *in.Cap, in.Append || in.LowAppend, true
	}
	return "", false, false
}

func extractEdits(c *ToolCall) []editReplacement {
	var in struct {
		OldString  *string `json:"old_string"`
		NewString  *string `json:"new_string"`
		ReplaceAll bool    `json:"replace_all"`
		Edits      []struct {
			OldString   *string `json:"old_string"`
			NewString   *string `json:"new_string"`
			ReplaceAll  bool    `json:"replace_all"`
			Target      *string `json:"Target"`
			Replacement *string `json:"Replacement"`
		} `json:"edits"`
		CapEdits []struct {
			Target      *string `json:"Target"`
			Replacement *string `json:"Replacement"`
		} `json:"Edits"`
		Target             *string `json:"Target"`
		Replacement        *string `json:"Replacement"`
		TargetContent      *string `json:"TargetContent"`
		ReplacementContent *string `json:"ReplacementContent"`
		ReplacementChunks  []struct {
			TargetContent      *string `json:"TargetContent"`
			ReplacementContent *string `json:"ReplacementContent"`
			AllowMultiple      bool    `json:"AllowMultiple"`
		} `json:"ReplacementChunks"`
	}
	if json.Unmarshal(c.Input, &in) != nil {
		return nil
	}
	var out []editReplacement
	if in.OldString != nil && in.NewString != nil {
		out = append(out, editReplacement{oldStr: *in.OldString, newStr: *in.NewString, replaceAll: in.ReplaceAll})
	}
	for _, e := range in.Edits {
		if e.OldString != nil && e.NewString != nil {
			out = append(out, editReplacement{oldStr: *e.OldString, newStr: *e.NewString, replaceAll: e.ReplaceAll})
		} else if e.Target != nil && e.Replacement != nil {
			out = append(out, editReplacement{oldStr: *e.Target, newStr: *e.Replacement, replaceAll: true})
		}
	}
	if in.Target != nil && in.Replacement != nil {
		out = append(out, editReplacement{oldStr: *in.Target, newStr: *in.Replacement, replaceAll: true})
	}
	for _, e := range in.CapEdits {
		if e.Target != nil && e.Replacement != nil {
			out = append(out, editReplacement{oldStr: *e.Target, newStr: *e.Replacement, replaceAll: true})
		}
	}
	if in.TargetContent != nil && in.ReplacementContent != nil {
		out = append(out, editReplacement{oldStr: *in.TargetContent, newStr: *in.ReplacementContent})
	}
	for _, ch := range in.ReplacementChunks {
		if ch.TargetContent != nil && ch.ReplacementContent != nil {
			out = append(out, editReplacement{oldStr: *ch.TargetContent, newStr: *ch.ReplacementContent, replaceAll: ch.AllowMultiple})
		}
	}
	return out
}

func applyEdits(src string, edits []editReplacement) (string, bool) {
	cur := src
	for _, e := range edits {
		if e.oldStr == "" {
			return "", false
		}
		if !strings.Contains(cur, e.oldStr) {
			return "", false
		}
		if e.replaceAll {
			cur = strings.ReplaceAll(cur, e.oldStr, e.newStr)
		} else {
			cur = strings.Replace(cur, e.oldStr, e.newStr, 1)
		}
	}
	return cur, true
}

func tryReconstructBaselineFromDisk(touches []FileTouch, calls map[string]*ToolCall, diskText string) (string, bool) {
	// Only attempt backward rewind when every write touch is an Edit/MultiEdit/edit_file
	// (no shell redirect and no full Write whose pre-write text is unknown).
	var editBatches [][]editReplacement
	hasWrite := false
	for _, t := range touches {
		if t.Mode != "write" {
			continue
		}
		c := calls[t.ToolID]
		if c == nil || c.IsError {
			continue
		}
		hasWrite = true
		switch c.Name {
		case "Edit", "MultiEdit", "edit_file", "replace_file_content", "multi_replace_file_content":
			eds := extractEdits(c)
			if len(eds) == 0 {
				return "", false
			}
			editBatches = append(editBatches, eds)
		default:
			return "", false
		}
	}
	if !hasWrite {
		return diskText, true
	}
	cur := diskText
	for i := len(editBatches) - 1; i >= 0; i-- {
		eds := editBatches[i]
		for j := len(eds) - 1; j >= 0; j-- {
			e := eds[j]
			if e.newStr == "" || strings.Count(cur, e.newStr) != 1 {
				return "", false
			}
			cur = strings.Replace(cur, e.newStr, e.oldStr, 1)
		}
	}
	return cur, true
}

func extractFullReadText(c *ToolCall) (string, bool) {
	if c == nil || !c.Paired || c.IsError {
		return "", false
	}
	var in struct {
		Offset     int `json:"offset"`
		Limit      int `json:"limit"`
		StartLine  int `json:"StartLine"`
		EndLine    int `json:"EndLine"`
		ByteOffset int `json:"ByteOffset"`
	}
	if json.Unmarshal(c.Input, &in) != nil {
		return "", false
	}
	if in.Offset > 0 || in.Limit > 0 || in.StartLine > 1 || in.EndLine > 0 || in.ByteOffset > 0 {
		return "", false
	}
	res := c.ResultText()
	if res == "" || strings.HasPrefix(res, "<persisted-output>") || strings.Contains(res, "output was truncated") {
		return "", false
	}
	switch c.Name {
	case "read_file", "view_file":
		// Strip optional Created At / Completed At envelope first.
		body := res
		for strings.HasPrefix(body, "Created At:") || strings.HasPrefix(body, "Completed At:") {
			if nl := strings.IndexByte(body, '\n'); nl >= 0 {
				body = body[nl+1:]
			} else {
				return "", false
			}
		}
		m := agReadHeaderRe.FindStringSubmatch(body)
		if m == nil {
			return "", false
		}
		start, _ := strconv.Atoi(m[1])
		end, _ := strconv.Atoi(m[2])
		total, _ := strconv.Atoi(m[3])
		if start != 1 || end != total {
			return "", false
		}
		rest := body[len(m[0]):]
		lines := strings.Split(rest, "\n")
		out := make([]string, 0, len(lines))
		for _, ln := range lines {
			out = append(out, agReadLineRe.ReplaceAllString(ln, ""))
		}
		return strings.Join(out, "\n"), true
	case "Read":
		lines := strings.Split(res, "\n")
		if len(lines) == 0 || !claudeReadLineRe.MatchString(lines[0]) {
			return "", false
		}
		out := make([]string, 0, len(lines))
		for idx, ln := range lines {
			if idx == len(lines)-1 && ln == "" {
				continue
			}
			if !claudeReadLineRe.MatchString(ln) {
				return "", false
			}
			out = append(out, claudeReadLineRe.ReplaceAllString(ln, ""))
		}
		return strings.Join(out, "\n") + "\n", true
	}
	return "", false
}

func editsFallbackDiff(name string, edits []editReplacement) (diff string, added, removed int) {
	var parts []string
	parts = append(parts, "--- a/"+name, "+++ b/"+name)
	for _, e := range edits {
		hunk, a, r := UnifiedDiff(name, e.oldStr, e.newStr, true, true)
		added += a
		removed += r
		for _, ln := range strings.Split(hunk, "\n") {
			if strings.HasPrefix(ln, "--- ") || strings.HasPrefix(ln, "+++ ") || ln == "" {
				continue
			}
			parts = append(parts, ln)
		}
	}
	res := strings.Join(parts, "\n")
	if len(res) > maxUnifiedDiffBytes {
		res = clip(res, maxUnifiedDiffBytes) + "\n… (diff truncated)"
	}
	return res, added, removed
}

// UnifiedDiff computes a standard unified diff with 3 lines of context and
// returns the diff text along with added and removed line counts.
func UnifiedDiff(name, before, after string, existedBefore, existsAfter bool) (diff string, added, removed int) {
	if before == after && existedBefore == existsAfter {
		return "", 0, 0
	}
	aLines := splitDiffLines(before)
	bLines := splitDiffLines(after)
	if !existedBefore {
		aLines = nil
	}
	if !existsAfter {
		bLines = nil
	}

	// Trim identical leading and trailing lines before running LCS.
	prefix := 0
	for prefix < len(aLines) && prefix < len(bLines) && aLines[prefix] == bLines[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(aLines)-prefix && suffix < len(bLines)-prefix &&
		aLines[len(aLines)-1-suffix] == bLines[len(bLines)-1-suffix] {
		suffix++
	}

	aMid := aLines[prefix : len(aLines)-suffix]
	bMid := bLines[prefix : len(bLines)-suffix]

	type diffOp struct {
		kind byte // ' ', '-', '+'
		line string
	}
	var midOps []diffOp
	if len(aMid)*len(bMid) <= maxDiffMatrixCells {
		dp := make([][]int, len(aMid)+1)
		for i := range dp {
			dp[i] = make([]int, len(bMid)+1)
		}
		for i := len(aMid) - 1; i >= 0; i-- {
			for j := len(bMid) - 1; j >= 0; j-- {
				if aMid[i] == bMid[j] {
					dp[i][j] = dp[i+1][j+1] + 1
				} else if dp[i+1][j] >= dp[i][j+1] {
					dp[i][j] = dp[i+1][j]
				} else {
					dp[i][j] = dp[i][j+1]
				}
			}
		}
		i, j := 0, 0
		for i < len(aMid) || j < len(bMid) {
			switch {
			case i < len(aMid) && j < len(bMid) && aMid[i] == bMid[j]:
				midOps = append(midOps, diffOp{' ', aMid[i]})
				i++
				j++
			case i < len(aMid) && (j == len(bMid) || dp[i+1][j] >= dp[i][j+1]):
				midOps = append(midOps, diffOp{'-', aMid[i]})
				removed++
				i++
			default:
				midOps = append(midOps, diffOp{'+', bMid[j]})
				added++
				j++
			}
		}
	} else {
		for _, ln := range aMid {
			midOps = append(midOps, diffOp{'-', ln})
			removed++
		}
		for _, ln := range bMid {
			midOps = append(midOps, diffOp{'+', ln})
			added++
		}
	}

	const ctx = 3
	preStart := max(0, prefix-ctx)
	sufEnd := min(suffix, ctx)

	ops := make([]diffOp, 0, (prefix-preStart)+len(midOps)+sufEnd)
	for i := preStart; i < prefix; i++ {
		ops = append(ops, diffOp{' ', aLines[i]})
	}
	ops = append(ops, midOps...)
	for i := 0; i < sufEnd; i++ {
		ops = append(ops, diffOp{' ', aLines[len(aLines)-suffix+i]})
	}

	// Group ops into hunks separated by > 2*ctx unchanged lines.
	type hunkSpan struct{ start, end int }
	var hunks []hunkSpan
	inHunk := false
	hStart := 0
	lastChange := 0
	for idx, op := range ops {
		if op.kind != ' ' {
			if !inHunk {
				inHunk = true
				hStart = max(0, idx-ctx)
			}
			lastChange = idx
		} else if inHunk && idx-lastChange > 2*ctx {
			hunks = append(hunks, hunkSpan{hStart, lastChange + ctx + 1})
			inHunk = false
		}
	}
	if inHunk {
		hunks = append(hunks, hunkSpan{hStart, min(len(ops), lastChange+ctx+1)})
	}

	var sb strings.Builder
	if existedBefore {
		sb.WriteString("--- a/" + name + "\n")
	} else {
		sb.WriteString("--- /dev/null\n")
	}
	if existsAfter {
		sb.WriteString("+++ b/" + name + "\n")
	} else {
		sb.WriteString("+++ /dev/null\n")
	}

	// Track 1-based line numbers at ops[0].
	baseA := preStart + 1
	baseB := preStart + 1
	curIdx := 0
	curA, curB := baseA, baseB
	advanceTo := func(target int) {
		for curIdx < target {
			if ops[curIdx].kind != '+' {
				curA++
			}
			if ops[curIdx].kind != '-' {
				curB++
			}
			curIdx++
		}
	}

	for _, h := range hunks {
		advanceTo(h.start)
		aStart, bStart := curA, curB
		aCount, bCount := 0, 0
		for k := h.start; k < h.end; k++ {
			if ops[k].kind != '+' {
				aCount++
			}
			if ops[k].kind != '-' {
				bCount++
			}
		}
		if aCount == 0 {
			aStart = 0
		}
		if bCount == 0 {
			bStart = 0
		}
		fmt.Fprintf(&sb, "@@ -%d,%d +%d,%d @@\n", aStart, aCount, bStart, bCount)
		for k := h.start; k < h.end; k++ {
			sb.WriteByte(ops[k].kind)
			sb.WriteString(ops[k].line)
			sb.WriteByte('\n')
		}
	}

	out := strings.TrimRight(sb.String(), "\n")
	if len(out) > maxUnifiedDiffBytes {
		out = clip(out, maxUnifiedDiffBytes) + "\n… (diff truncated)"
	}
	return out, added, removed
}

func splitDiffLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.TrimSuffix(s, "\n")
	return strings.Split(s, "\n")
}

func validTextBytes(b []byte) bool {
	for _, c := range b {
		if c == 0 {
			return false
		}
	}
	return utf8.Valid(b)
}

func capSnapshotText(s string) (string, bool) {
	if len(s) <= maxSnapshotTextBytes {
		return s, false
	}
	return clip(s, maxSnapshotTextBytes), true
}
