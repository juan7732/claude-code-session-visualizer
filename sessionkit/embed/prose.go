package embed

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// nonProseTools are tools whose outputs are structural edits, directory/match
// listings, or state acks rather than prose documents or help text.
var nonProseTools = map[string]bool{
	"Edit":                  true,
	"MultiEdit":             true,
	"Write":                 true,
	"Glob":                  true,
	"LS":                    true,
	"Grep":                  true,
	"TodoWrite":             true,
	"NotebookEdit":          true,
	"edit_file":             true,
	"write_file":            true,
	"list_dir":              true,
	"find_by_name":          true,
	"grep_search":           true,
	"update_steps":          true,
	"update_focus":          true,
	"manage_task":           true,
	"manage_subagents":      true,
	"schedule":              true,
	"swarm":                 true,
	"swarm_wait":            true,
	"ask_custom_permission": true,
}

// ProseToolChunks cuts a tool_result segment into vector-eligible pieces,
// keeping only pieces that read as natural-language prose or CLI/documentation
// help text while leaving JSON, code, diffs, stack traces, and command logs to
// keyword search (#4). Returned byte offsets index directly into text.
func ProseToolChunks(tool, text string, max int) []Piece {
	if nonProseTools[tool] {
		return nil
	}
	if len(text) < 80 || len(text) > 128<<10 {
		return nil
	}
	trimmed := strings.TrimSpace(text)
	if looksStructuredBlob(trimmed) {
		return nil
	}
	candidates := Chunks(text, max)
	if len(candidates) == 0 {
		return nil
	}
	var out []Piece
	isShell := tool == "Bash" || tool == "run_command"
	for _, p := range candidates {
		pieceText := text[p.Start : p.Start+p.Len]
		if !IsProsePiece(pieceText) {
			continue
		}
		if isShell && !isCLIHelpPiece(pieceText) {
			continue
		}
		out = append(out, p)
	}
	return out
}

func isCLIHelpPiece(s string) bool {
	for _, m := range []string{"Usage:", "Flags:", "Available Commands:", "Global Flags:", "Commands:\n", "Options:\n"} {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

func looksStructuredBlob(trimmed string) bool {
	if len(trimmed) == 0 {
		return true
	}
	if (trimmed[0] == '{' && trimmed[len(trimmed)-1] == '}') ||
		(trimmed[0] == '[' && trimmed[len(trimmed)-1] == ']') {
		return true
	}
	if strings.HasPrefix(trimmed, "diff --git ") ||
		strings.Contains(trimmed, "\n@@ -") ||
		strings.Contains(trimmed, "Traceback (most recent call last)") ||
		strings.Contains(trimmed, "\ngoroutine ") {
		return true
	}
	return false
}

// IsProsePiece reports whether a single chunk of tool output reads as English
// prose, Markdown documentation, or CLI --help descriptions rather than source
// code, JSON, paths, or log noise.
func IsProsePiece(chunk string) bool {
	clean := stripToolGutter(chunk)
	if len(clean) < 80 {
		return false
	}

	var (
		totalRunes    int
		letters       int
		wordSeps      int
		codeSymbols   int
		pathChars     int
		proseWords    int
		curWordRunes  int
		curWordAllLet = true
		prevSpace     = true
	)

	for i := 0; i < len(clean); {
		r, size := utf8.DecodeRuneInString(clean[i:])
		i += size
		if r == '\r' {
			continue
		}
		if r != '\n' {
			totalRunes++
		}
		if unicode.IsSpace(r) {
			if !prevSpace {
				wordSeps++
				if curWordRunes >= 3 && curWordAllLet {
					proseWords++
				}
				curWordRunes = 0
				curWordAllLet = true
			}
			prevSpace = true
			continue
		}
		prevSpace = false

		if unicode.IsLetter(r) {
			letters++
			curWordRunes++
		} else if r == '\'' || r == '-' {
			curWordRunes++
		} else {
			curWordAllLet = false
		}

		switch r {
		case '{', '}', ';', '=', '[', ']', '<', '>', '\\', '|', '$', '^', '~':
			codeSymbols++
		case '/', '_':
			pathChars++
		}
	}
	if !prevSpace && curWordRunes >= 3 && curWordAllLet {
		proseWords++
	}

	if letters < 80 || proseWords < 14 || totalRunes == 0 {
		return false
	}
	if float64(codeSymbols)/float64(totalRunes) >= 0.035 {
		return false
	}
	if float64(pathChars)/float64(totalRunes) >= 0.055 {
		return false
	}
	sepRatio := float64(wordSeps) / float64(letters)
	if sepRatio < 0.11 || sepRatio > 0.34 {
		return false
	}
	return hasProseStructure(clean)
}

func hasProseStructure(s string) bool {
	clauses := 0
	for _, marker := range []string{". ", ".\n", "? ", "?\n", "! ", "!\n", "; ", " — ", ": "} {
		clauses += strings.Count(s, marker)
		if clauses >= 2 {
			return true
		}
	}
	for _, docMarker := range []string{"Usage:", "Flags:", "Commands:", "Options:", "# ", "## ", "---\nname:"} {
		if strings.Contains(s, docMarker) {
			return true
		}
	}
	return false
}

// stripToolGutter removes Read/read_file line-number prefixes and Antigravity
// timing headers solely for prose-density scoring.
func stripToolGutter(s string) string {
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "Created At: 20") ||
			strings.HasPrefix(trimmed, "Completed At: 20") ||
			strings.HasPrefix(trimmed, "Showing lines ") ||
			strings.HasPrefix(trimmed, "Command exited with code ") {
			continue
		}
		out = append(out, trimLineNumberPrefix(line))
	}
	return strings.Join(out, "\n")
}

func trimLineNumberPrefix(line string) string {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	digits := 0
	for i < len(line) && line[i] >= '0' && line[i] <= '9' {
		i++
		digits++
	}
	if digits == 0 || digits > 6 || i >= len(line) {
		return line
	}
	if strings.HasPrefix(line[i:], "→") {
		return line[i+len("→"):]
	}
	if (line[i] == ':' || line[i] == '\t') && (i+1 == len(line) || line[i+1] == ' ' || line[i+1] == '\t' || line[i+1] == '#') {
		if i+1 < len(line) && line[i+1] == ' ' {
			return line[i+2:]
		}
		return line[i+1:]
	}
	return line
}
