package repo

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"

	"github.com/otelsight/otelsight/internal/cli"
)

// TestAgentSkill keeps the skill, the plugin and the MCP docs in step with the
// tools otelsight mcp serves: every tool they name exists, and every tool is
// documented.
func TestAgentSkill(t *testing.T) {
	tools := map[string]bool{}
	for _, n := range cli.MCPToolNames() {
		tools[n] = true
	}
	named := regexp.MustCompile(`otelsight_[a-z_]+`)

	skill := string(read(t, "skills/otelsight/SKILL.md"))
	parts := strings.SplitN(skill, "---\n", 3)
	if len(parts) != 3 || parts[0] != "" {
		t.Fatal("SKILL.md must start with YAML front matter")
	}
	var fm struct{ Name, Description string }
	if err := yaml.Unmarshal([]byte(parts[1]), &fm); err != nil {
		t.Fatal(err)
	}
	if fm.Name != "otelsight" || len(fm.Description) < 50 || len(fm.Description) > 1024 {
		t.Errorf("front matter: name %q, description of %d characters", fm.Name, len(fm.Description))
	}
	for _, n := range named.FindAllString(skill, -1) {
		if !tools[n] {
			t.Errorf("SKILL.md names %s, which otelsight mcp does not serve", n)
		}
	}

	doc := string(read(t, "docs/mcp.md"))
	var inDoc []string
	for n := range tools {
		if !strings.Contains(doc, "`"+n+"`") {
			t.Errorf("docs/mcp.md does not document %s", n)
		}
	}
	for _, n := range named.FindAllString(doc, -1) {
		if !tools[n] {
			inDoc = append(inDoc, n)
		}
	}
	if inDoc != nil {
		t.Errorf("docs/mcp.md names tools otelsight mcp does not serve: %v", inDoc)
	}

	var plugin struct {
		Name       string
		MCPServers map[string]struct {
			Command string
			Args    []string
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(read(t, ".claude-plugin/plugin.json"), &plugin); err != nil {
		t.Fatal(err)
	}
	s := plugin.MCPServers["otelsight"]
	if plugin.Name != "otelsight" || s.Command != "otelsight" || !reflect.DeepEqual(s.Args, []string{"mcp"}) {
		t.Errorf("plugin.json: %+v", plugin)
	}
	var market struct {
		Plugins []struct{ Name, Source string }
	}
	if err := json.Unmarshal(read(t, ".claude-plugin/marketplace.json"), &market); err != nil {
		t.Fatal(err)
	}
	if len(market.Plugins) != 1 || market.Plugins[0].Name != "otelsight" || market.Plugins[0].Source != "./" {
		t.Errorf("marketplace.json: %+v", market)
	}
}

func read(t *testing.T, rel string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	return b
}
