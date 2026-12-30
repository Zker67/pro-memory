package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/history"
)

// Follow the bundled Skill, compare it with the live MCP registry and exercise
// the documented history examples directly against an isolated CLI fixture.
// Do not hand Markdown to a shell or run the installed executable.
func TestHistorySkillExamples(t *testing.T) {
	base := filepath.Join("..", "..", "skills", "pro-memory")
	entry, err := os.ReadFile(filepath.Join(base, "SKILL.md"))
	const ref = "references/history.md"
	if err != nil || strings.Count(string(entry), "]("+ref+")") != 1 {
		t.Fatalf("expected one reachable history reference: %v", err)
	}
	doc, err := os.ReadFile(filepath.Join(base, ref))
	if err != nil {
		t.Fatal(err)
	}
	home, dir := historyCLIFixture(t)
	t.Chdir(dir)
	server := mcpClient(t, home, dir, "2025-11-25")
	registered, err := server.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	tools := map[string]bool{}
	for _, tool := range registered.Tools {
		if strings.HasPrefix(tool.Name, "history_") {
			tools[tool.Name] = false
		}
	}
	results := readHistoryJSON[history.Results](t, "search", "导出格式", "--agent", "codex")
	if len(results.Sessions) != 1 || results.Sessions[0].MessageID == 0 {
		t.Fatal("missing fixture reference")
	}
	hit := results.Sessions[0]
	example := regexp.MustCompile("`pro-memory history ([^`]+)`")
	word := regexp.MustCompile(`"[^"]*"|\S+`)
	for _, line := range strings.Split(string(doc), "\n") {
		match := example.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		args := word.FindAllString(match[1], -1)
		for i, arg := range args {
			switch arg {
			case "<session>":
				args[i] = hit.Ref
			case "<message_id>":
				args[i] = strconv.FormatInt(hit.MessageID, 10)
			default:
				args[i] = strings.Trim(arg, `"`)
			}
		}
		name := "history_" + args[0]
		if _, ok := tools[name]; !ok || !strings.Contains(line, "`"+name+"`") {
			t.Fatalf("no matching MCP tool for %s", match[1])
		}
		raw, err := callHistoryCLI(t, args...)
		if err != nil || !json.Valid([]byte(raw)) || strings.Contains(raw, "syntheticCredential") {
			t.Fatalf("invalid Skill example %s: %v", name, err)
		}
		tools[name] = true
	}
	for name, exercised := range tools {
		if !exercised {
			t.Errorf("missing working CLI example for %s", name)
		}
	}
}
