package primitives

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juan7732/claude-code-session-visualizer/sessionkit/store"
)

func TestAntigravityPrimitivesDiscoveryAndRedaction(t *testing.T) {
	root := t.TempDir()
	claudeDir := filepath.Join(root, ".claude")
	cfgDir := filepath.Join(root, ".gemini", "config")
	agDir := filepath.Join(root, ".gemini", "antigravity")
	projDir := filepath.Join(root, "ws", "tools")

	for _, d := range []string{
		claudeDir,
		filepath.Join(cfgDir, "plugins", "looker-plugin", "skills", "lookml"),
		filepath.Join(projDir, ".agents", "rules"),
		filepath.Join(projDir, ".agents", "skills", "ergo-flow"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	write := func(p, content string) {
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(projDir, "GEMINI.md"), "# Gemini Rules\nUse Go 1.27.\n")
	write(filepath.Join(projDir, "AGENTS.md"), "# Agent Rules\nPreserve archives.\n")
	write(filepath.Join(projDir, ".agents", "rules", "safety.md"), "# Safety\nRead-only ~/.gemini.\n")
	write(filepath.Join(projDir, ".agents", "skills", "ergo-flow", "SKILL.md"), "---\nname: ergo-flow\ndescription: Ergo workspace helper\n---\nSteps.\n")
	write(filepath.Join(cfgDir, "plugins", "looker-plugin", "plugin.json"), `{"id":"official/looker","name":"looker","version":"1.2.0","description":"Looker MCP bundle"}`)
	write(filepath.Join(cfgDir, "plugins", "looker-plugin", "skills", "lookml", "SKILL.md"), "---\nname: lookml\ndescription: Validate LookML\n---\nBody.\n")
	write(filepath.Join(cfgDir, "mcp_config.json"), `{"mcpServers":{"bigquery":{"command":"/usr/local/bin/bq-mcp","args":["--key","super-secret-api-key"],"env":{"API_TOKEN":"never-copy-me"}}}}`)

	st, err := store.Open(filepath.Join(root, ".sessionkit", "skit.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	rep, err := Read(st, Places{
		ClaudeDir:       claudeDir,
		GeminiConfigDir: cfgDir,
		AntigravityDir:  agDir,
		Dirs:            []string{projDir},
	}, Options{})
	if err != nil {
		t.Fatal(err)
	}

	have := map[string]Item{}
	for _, it := range rep.Items {
		have[it.Kind+":"+it.Name] = it
		for _, d := range it.Definitions {
			for _, v := range d.Detail {
				if strings.Contains(v, "super-secret-api-key") || strings.Contains(v, "never-copy-me") {
					t.Fatalf("secret leaked in primitive detail: %+v", d)
				}
			}
		}
	}

	for _, want := range []string{
		"instructions:" + filepath.Join(projDir, "GEMINI.md"),
		"instructions:" + filepath.Join(projDir, "AGENTS.md"),
		"instructions:" + filepath.Join(projDir, ".agents", "rules", "safety.md"),
		"skill:ergo-flow",
		"skill:lookml",
		"plugin:looker",
		"connector:bigquery",
	} {
		if _, ok := have[want]; !ok {
			t.Fatalf("missing discovered primitive %q in %+v", want, have)
		}
	}
}
