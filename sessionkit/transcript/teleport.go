package transcript

import (
	"encoding/json"
	"regexp"
	"strings"
)

var absUserPathRe = regexp.MustCompile(`/(?:Users|home)/([A-Za-z0-9._-]+)((?:/[A-Za-z0-9._-]+)+)`)

// actionKey groups assistant records into Actions. Normal Claude Code transcripts
// group blocks of one API response by RequestID. Teleported transcripts
// (`teleported-from`, issue #15) stamp a separate RequestID on every content
// block of the same message, inflating action counts and multiplying usage;
// grouping by Message.ID puts the blocks of one API message back into one Action.
func (s *Session) actionKey(r *Record) string {
	if s.Recovered && r.Message != nil && r.Message.ID != "" {
		return "msg:" + r.Message.ID
	}
	if r.RequestID != "" {
		return r.RequestID
	}
	return "uuid:" + r.UUID
}

// MessageIDs returns the session's distinct non-empty assistant MessageIDs in
// action order. Used to detect duplicate or subset `claude --teleport` pulls
// of the same conversation (#15).
func (s *Session) MessageIDs() []string {
	if s == nil || len(s.Actions) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(s.Actions))
	out := make([]string, 0, len(s.Actions))
	for _, a := range s.Actions {
		if a.MessageID == "" || seen[a.MessageID] {
			continue
		}
		seen[a.MessageID] = true
		out = append(out, a.MessageID)
	}
	return out
}

// ProjectSlugForCwd converts an absolute directory path into Claude Code's
// project folder slug (e.g. "/Users/jrv/ergo-workspaces/tools" ->
// "-Users-jrv-ergo-workspaces-tools").
func ProjectSlugForCwd(cwd string) string {
	cwd = strings.TrimRight(strings.TrimSpace(cwd), "/")
	if cwd == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(cwd))
	for i := 0; i < len(cwd); i++ {
		ch := cwd[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_' {
			b.WriteByte(ch)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

// inferTeleportedOrigin inspects tool-call paths on a `teleported-from`
// session to recover the workspace directory and machine where the session
// actually ran, rather than the local directory where `claude --teleport` was
// invoked (#15).
func (s *Session) inferTeleportedOrigin() {
	if s == nil || !s.Recovered {
		return
	}
	wsCounts := map[string]int{}
	userCounts := map[string]int{}

	considerPath := func(p string) {
		for _, m := range absUserPathRe.FindAllStringSubmatch(p, -1) {
			user := m[1]
			rest := m[2] // starts with "/"
			parts := strings.Split(strings.TrimPrefix(rest, "/"), "/")
			if len(parts) == 0 || parts[0] == "" {
				continue
			}
			first := parts[0]
			if strings.HasPrefix(first, ".") || first == "Library" || first == "Downloads" || first == "Desktop" {
				continue
			}
			userCounts[user]++
			prefix := extractUsersPrefix(m[0], user)
			if isWorkspaceContainer(first) && len(parts) >= 2 && !strings.HasPrefix(parts[1], ".") {
				wsCounts[prefix+"/"+first+"/"+parts[1]] += 2
			} else if len(parts) >= 2 {
				wsCounts[prefix+"/"+first]++
			}
		}
	}

	for _, c := range s.ToolCalls {
		if len(c.Input) == 0 {
			continue
		}
		var fields map[string]any
		if json.Unmarshal(c.Input, &fields) == nil {
			for _, k := range []string{"file_path", "path", "notebook_path", "cwd", "command"} {
				if v, ok := fields[k].(string); ok && v != "" {
					considerPath(v)
				}
			}
		} else {
			considerPath(string(c.Input))
		}
	}

	bestWS, bestWSN := "", 0
	for ws, n := range wsCounts {
		if n > bestWSN || (n == bestWSN && ws < bestWS) {
			bestWS, bestWSN = ws, n
		}
	}
	if bestWS != "" {
		s.InferredCwd = bestWS
		if bestWS != s.Cwd {
			if s.Cwd != "" {
				s.TeleportedIntoCwd = s.Cwd
			}
			s.Cwd = bestWS
			cwds := []string{bestWS}
			for _, existing := range s.Cwds {
				if existing != bestWS {
					cwds = append(cwds, existing)
				}
			}
			s.Cwds = cwds
		}
	}

	if s.OriginHost == "" {
		bestUser, bestUserN := "", 0
		for u, n := range userCounts {
			if n > bestUserN || (n == bestUserN && u < bestUser) {
				bestUser, bestUserN = u, n
			}
		}
		if bestUser != "" {
			s.OriginHost = hostForUsername(bestUser)
		}
	}
}

func extractUsersPrefix(fullMatch, user string) string {
	if strings.HasPrefix(fullMatch, "/home/") {
		return "/home/" + user
	}
	return "/Users/" + user
}

func isWorkspaceContainer(dir string) bool {
	switch strings.ToLower(dir) {
	case "ergo-workspaces", "workspaces", "workspace", "projects", "repos", "code", "src", "dev", "git":
		return true
	}
	return strings.HasSuffix(strings.ToLower(dir), "-workspaces")
}

func hostForUsername(user string) string {
	switch user {
	case "jrv":
		return "air"
	case "juanv":
		return "mbp-1"
	default:
		return strings.ToLower(user)
	}
}
