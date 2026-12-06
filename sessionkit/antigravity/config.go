package antigravity

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/claudeconfig"
)

// ConfigSnapshot describes how Antigravity is configured on this Mac (#23):
// live daemons, redacted settings, MCP servers, installed plugins, known
// projects, instruction files (metadata only), and skills. Strictly read-only.
type ConfigSnapshot struct {
	AppDataDir    string          `json:"app_data_dir"`
	ConfigDir     string          `json:"config_dir"`
	Exists        bool            `json:"exists"`
	Conversations int             `json:"conversations"`
	Daemons       []DaemonInfo    `json:"daemons"`
	SettingsPath  string          `json:"settings_path,omitempty"`
	Settings      map[string]any  `json:"settings,omitempty"`
	MCPServers    []MCPServerInfo `json:"mcp_servers"`
	Plugins       []PluginInfo    `json:"plugins"`
	Projects      []ProjectInfo   `json:"projects"`
	Instructions  []FileSummary   `json:"instructions"`
	Skills        []SkillInfo     `json:"skills"`
}

// MCPServerInfo describes one MCP server configured in user or plugin mcp_config.json.
// Arguments, environment variables, and headers are never copied; only transport and program/host.
type MCPServerInfo struct {
	Name      string `json:"name"`
	Scope     string `json:"scope"`     // "user" or "plugin:<dir>"
	Transport string `json:"transport"` // "stdio" or "http"
	Program   string `json:"program,omitempty"`
	URL       string `json:"url,omitempty"`
	Disabled  bool   `json:"disabled,omitempty"`
}

// PluginInfo summarises an installed Antigravity plugin under <configDir>/plugins/<dir>.
type PluginInfo struct {
	Dir         string   `json:"dir"`
	Name        string   `json:"name"`
	DisplayName string   `json:"display_name,omitempty"`
	Description string   `json:"description,omitempty"`
	Version     string   `json:"version,omitempty"`
	Disabled    bool     `json:"disabled,omitempty"`
	Skills      []string `json:"skills"`
	Agents      []string `json:"agents"`
	MCPServers  []string `json:"mcp_servers"`
	HasRules    bool     `json:"has_rules,omitempty"`
	HasHooks    bool     `json:"has_hooks,omitempty"`
}

// FileSummary lists an instruction file (GEMINI.md / AGENTS.md) without reading its prose out.
type FileSummary struct {
	Path     string    `json:"path"`
	Kind     string    `json:"kind"` // "GEMINI.md" or "AGENTS.md"
	Project  string    `json:"project,omitempty"`
	Bytes    int64     `json:"bytes"`
	Lines    int       `json:"lines"`
	Modified time.Time `json:"modified"`
}

// SkillInfo summarises one Antigravity SKILL.md definition.
type SkillInfo struct {
	Name   string `json:"name"`
	Scope  string `json:"scope"` // "user", "plugin:<dir>", "builtin", or "project"
	Path   string `json:"path"`
	OnDisk bool   `json:"on_disk"`
}

// ReadConfig inspects Antigravity's app-data and Gemini config directories
// strictly read-only, redacting any secret values.
func ReadConfig(appDataDir, configDir string, extraDirs []string) (*ConfigSnapshot, error) {
	if appDataDir == "" {
		appDataDir, _ = AppDataDir()
	}
	if configDir == "" {
		configDir, _ = ConfigDir()
	}
	snap := &ConfigSnapshot{
		AppDataDir:   appDataDir,
		ConfigDir:    configDir,
		Daemons:      []DaemonInfo{},
		MCPServers:   []MCPServerInfo{},
		Plugins:      []PluginInfo{},
		Projects:     []ProjectInfo{},
		Instructions: []FileSummary{},
		Skills:       []SkillInfo{},
	}

	if appDataDir != "" {
		if st, err := os.Stat(appDataDir); err == nil && st.IsDir() {
			snap.Exists = true
		}
		if d := ReadDaemons(filepath.Join(appDataDir, "daemon")); len(d) > 0 {
			snap.Daemons = d
		}
		if entries, err := os.ReadDir(filepath.Join(appDataDir, "brain")); err == nil {
			for _, e := range entries {
				if e.IsDir() && convUUIDRe.MatchString(e.Name()) {
					if _, _, ok := findTranscriptLog(filepath.Join(appDataDir, "brain", e.Name())); ok {
						snap.Conversations++
					}
				}
			}
		}
	}
	if configDir != "" {
		if st, err := os.Stat(configDir); err == nil && st.IsDir() {
			snap.Exists = true
		}
	}

	// 1. Settings (redacted): check <configDir>/config.json and ~/.gemini/settings.json.
	var settingsCandidates []string
	if configDir != "" {
		settingsCandidates = append(settingsCandidates,
			filepath.Join(configDir, "settings.json"),
			filepath.Join(filepath.Dir(configDir), "settings.json"),
			filepath.Join(configDir, "config.json"),
		)
	}
	for _, p := range settingsCandidates {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var m map[string]any
		if json.Unmarshal(stripJSONC(raw), &m) != nil || len(m) == 0 {
			continue
		}
		snap.SettingsPath = p
		// If `userSettings` is present inside config.json, surface `userSettings` + scalar flags cleanly
		// while dropping bulky permission/token state maps before redaction.
		cleaned := make(map[string]any)
		for k, v := range m {
			low := strings.ToLower(k)
			if strings.Contains(low, "permission") || strings.Contains(low, "oauth") || strings.Contains(low, "account") {
				continue
			}
			cleaned[k] = v
		}
		snap.Settings = claudeconfig.RedactMap(cleaned)
		break
	}

	// 2. Projects.
	var projectFolders []string
	if configDir != "" {
		pm := ReadProjects(filepath.Join(configDir, "projects"))
		for _, p := range pm {
			snap.Projects = append(snap.Projects, p)
			projectFolders = append(projectFolders, p.Folders...)
		}
		sort.Slice(snap.Projects, func(i, j int) bool {
			if snap.Projects[i].Name != snap.Projects[j].Name {
				return snap.Projects[i].Name < snap.Projects[j].Name
			}
			return snap.Projects[i].ID < snap.Projects[j].ID
		})
	}
	projectFolders = append(projectFolders, extraDirs...)

	// 3. User MCP servers (<appDataDir>/mcp_config.json and <configDir>/mcp_config.json).
	seenMCP := map[string]bool{}
	addMCPFile := func(path, scope string) {
		for _, srv := range readMCPConfig(path, scope) {
			key := srv.Scope + "\x00" + srv.Name
			if !seenMCP[key] {
				seenMCP[key] = true
				snap.MCPServers = append(snap.MCPServers, srv)
			}
		}
	}
	if appDataDir != "" {
		addMCPFile(filepath.Join(appDataDir, "mcp_config.json"), "user")
	}
	if configDir != "" {
		addMCPFile(filepath.Join(configDir, "mcp_config.json"), "user")
	}

	// 4. Plugins (<configDir>/plugins/*).
	if configDir != "" {
		pluginsDir := filepath.Join(configDir, "plugins")
		if entries, err := os.ReadDir(pluginsDir); err == nil {
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), ".") {
					continue
				}
				pDir := filepath.Join(pluginsDir, e.Name())
				if st, serr := os.Stat(pDir); serr != nil || !st.IsDir() {
					continue
				}
				manifestBytes, err := os.ReadFile(filepath.Join(pDir, "plugin.json"))
				if err != nil {
					continue
				}
				var manifest struct {
					Name        string `json:"name"`
					DisplayName string `json:"displayName"`
					Description string `json:"description"`
					Version     string `json:"version"`
					Disabled    bool   `json:"disabled"`
				}
				if json.Unmarshal(stripJSONC(manifestBytes), &manifest) != nil {
					continue
				}
				pi := PluginInfo{
					Dir:         e.Name(),
					Name:        manifest.Name,
					DisplayName: manifest.DisplayName,
					Description: manifest.Description,
					Version:     manifest.Version,
					Disabled:    manifest.Disabled,
					Skills:      []string{},
					Agents:      []string{},
					MCPServers:  []string{},
				}
				if pi.Name == "" {
					pi.Name = e.Name()
				}
				if skEntries, err := os.ReadDir(filepath.Join(pDir, "skills")); err == nil {
					for _, se := range skEntries {
						if !se.IsDir() {
							continue
						}
						skPath := filepath.Join(pDir, "skills", se.Name(), "SKILL.md")
						if st, serr := os.Lstat(skPath); serr == nil && st.Mode().IsRegular() {
							pi.Skills = append(pi.Skills, se.Name())
							snap.Skills = append(snap.Skills, SkillInfo{
								Name:   se.Name(),
								Scope:  "plugin:" + pi.Name,
								Path:   skPath,
								OnDisk: true,
							})
						}
					}
				}
				if agEntries, err := os.ReadDir(filepath.Join(pDir, "agents")); err == nil {
					for _, ae := range agEntries {
						if !ae.IsDir() && strings.HasSuffix(ae.Name(), ".md") {
							pi.Agents = append(pi.Agents, strings.TrimSuffix(ae.Name(), ".md"))
						}
					}
				}
				for _, srv := range readMCPConfig(filepath.Join(pDir, "mcp_config.json"), "plugin:"+pi.Name) {
					pi.MCPServers = append(pi.MCPServers, srv.Name)
					key := srv.Scope + "\x00" + srv.Name
					if !seenMCP[key] {
						seenMCP[key] = true
						snap.MCPServers = append(snap.MCPServers, srv)
					}
				}
				if st, serr := os.Lstat(filepath.Join(pDir, "rules", "AGENTS.md")); serr == nil && st.Mode().IsRegular() {
					pi.HasRules = true
				}
				if st, serr := os.Lstat(filepath.Join(pDir, "hooks.json")); serr == nil && st.Mode().IsRegular() {
					pi.HasHooks = true
				}
				sort.Strings(pi.Skills)
				sort.Strings(pi.Agents)
				sort.Strings(pi.MCPServers)
				snap.Plugins = append(snap.Plugins, pi)
			}
		}
	}
	sort.Slice(snap.Plugins, func(i, j int) bool { return snap.Plugins[i].Name < snap.Plugins[j].Name })
	sort.Slice(snap.MCPServers, func(i, j int) bool {
		if snap.MCPServers[i].Scope != snap.MCPServers[j].Scope {
			return snap.MCPServers[i].Scope < snap.MCPServers[j].Scope
		}
		return snap.MCPServers[i].Name < snap.MCPServers[j].Name
	})

	// 5. Standalone user & builtin skills.
	scanSkillDir := func(dir, scope string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			skPath := filepath.Join(dir, e.Name(), "SKILL.md")
			if st, serr := os.Lstat(skPath); serr == nil && st.Mode().IsRegular() {
				snap.Skills = append(snap.Skills, SkillInfo{
					Name:   e.Name(),
					Scope:  scope,
					Path:   skPath,
					OnDisk: true,
				})
			}
		}
	}
	if configDir != "" {
		scanSkillDir(filepath.Join(configDir, "skills"), "user")
	}
	if appDataDir != "" {
		scanSkillDir(filepath.Join(appDataDir, "skills"), "user")
		scanSkillDir(filepath.Join(appDataDir, "builtin", "skills"), "builtin")
	}
	for _, folder := range projectFolders {
		scanSkillDir(filepath.Join(folder, ".agent", "skills"), "project")
		scanSkillDir(filepath.Join(folder, ".agents", "skills"), "project")
	}
	sort.Slice(snap.Skills, func(i, j int) bool {
		if snap.Skills[i].Name != snap.Skills[j].Name {
			return snap.Skills[i].Name < snap.Skills[j].Name
		}
		return snap.Skills[i].Scope < snap.Skills[j].Scope
	})

	// 6. Instruction files (`GEMINI.md`, `AGENTS.md`) — metadata only, never text.
	seenInst := map[string]bool{}
	addInst := func(path, kind, project string) {
		clean := filepath.Clean(path)
		if seenInst[clean] {
			return
		}
		st, err := os.Lstat(clean)
		if err != nil || !st.Mode().IsRegular() {
			return
		}
		seenInst[clean] = true
		lines := 0
		if b, rerr := os.ReadFile(clean); rerr == nil && len(b) > 0 {
			lines = bytes.Count(b, []byte{'\n'})
			if b[len(b)-1] != '\n' {
				lines++
			}
		}
		snap.Instructions = append(snap.Instructions, FileSummary{
			Path:     clean,
			Kind:     kind,
			Project:  project,
			Bytes:    st.Size(),
			Lines:    lines,
			Modified: st.ModTime().UTC(),
		})
	}
	if configDir != "" {
		geminiRoot := filepath.Dir(configDir)
		addInst(filepath.Join(geminiRoot, "GEMINI.md"), "GEMINI.md", "")
		addInst(filepath.Join(configDir, "GEMINI.md"), "GEMINI.md", "")
		addInst(filepath.Join(configDir, "AGENTS.md"), "AGENTS.md", "")
	}
	for _, folder := range projectFolders {
		addInst(filepath.Join(folder, "GEMINI.md"), "GEMINI.md", folder)
		addInst(filepath.Join(folder, "AGENTS.md"), "AGENTS.md", folder)
	}
	sort.Slice(snap.Instructions, func(i, j int) bool { return snap.Instructions[i].Path < snap.Instructions[j].Path })

	return snap, nil
}

func readMCPConfig(path, scope string) []MCPServerInfo {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc struct {
		MCPServers map[string]struct {
			Command   string `json:"command"`
			URL       string `json:"url"`
			ServerURL string `json:"serverUrl"`
			Disabled  bool   `json:"disabled"`
		} `json:"mcpServers"`
	}
	if json.Unmarshal(stripJSONC(b), &doc) != nil || len(doc.MCPServers) == 0 {
		return nil
	}
	var out []MCPServerInfo
	for name, cfg := range doc.MCPServers {
		info := MCPServerInfo{
			Name:     name,
			Scope:    scope,
			Disabled: cfg.Disabled,
		}
		u := cfg.URL
		if u == "" {
			u = cfg.ServerURL
		}
		if u != "" {
			info.Transport = "http"
			red := claudeconfig.RedactMap(map[string]any{"url": u})
			if s, ok := red["url"].(string); ok {
				info.URL = s
			}
		} else {
			info.Transport = "stdio"
			if cfg.Command != "" {
				info.Program = filepath.Base(cfg.Command)
			}
		}
		out = append(out, info)
	}
	return out
}

// stripJSONC removes // line comments, /* */ block comments, and trailing commas
// outside JSON strings so JSONC files (`plugin.json`) unmarshal cleanly.
func stripJSONC(src []byte) []byte {
	var out bytes.Buffer
	inStr := false
	esc := false
	for i := 0; i < len(src); i++ {
		c := src[i]
		if inStr {
			out.WriteByte(c)
			if esc {
				esc = false
			} else if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if c == '"' {
			inStr = true
			out.WriteByte(c)
			continue
		}
		if c == '/' && i+1 < len(src) && src[i+1] == '/' {
			for i < len(src) && src[i] != '\n' {
				i++
			}
			if i < len(src) {
				out.WriteByte('\n')
			}
			continue
		}
		if c == '/' && i+1 < len(src) && src[i+1] == '*' {
			i += 2
			for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
				i++
			}
			i++
			continue
		}
		out.WriteByte(c)
	}
	// Strip trailing commas before `}` or `]`.
	clean := out.Bytes()
	var final bytes.Buffer
	inStr = false
	esc = false
	for i := 0; i < len(clean); i++ {
		c := clean[i]
		if inStr {
			final.WriteByte(c)
			if esc {
				esc = false
			} else if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if c == '"' {
			inStr = true
			final.WriteByte(c)
			continue
		}
		if c == ',' {
			j := i + 1
			for j < len(clean) && (clean[j] == ' ' || clean[j] == '\t' || clean[j] == '\r' || clean[j] == '\n') {
				j++
			}
			if j < len(clean) && (clean[j] == '}' || clean[j] == ']') {
				continue
			}
		}
		final.WriteByte(c)
	}
	return final.Bytes()
}
