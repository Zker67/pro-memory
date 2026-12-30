package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/history"
	"github.com/Zker67/pro-memory/internal/shared"
)

// Verify the bundled examples directly against both transports. Do not
// execute Markdown in a shell or use data outside the isolated fixture.
func TestMemorySkillExamples(t *testing.T) {
	base := filepath.Join("..", "..", "skills", "pro-memory")
	entry, err := os.ReadFile(filepath.Join(base, "SKILL.md"))
	const ref = "references/shared-memory.md"
	if err != nil || strings.Count(string(entry), "]("+ref+")") != 1 {
		t.Fatalf("expected one shared memory reference: %v", err)
	}
	doc, err := os.ReadFile(filepath.Join(base, ref))
	if err != nil {
		t.Fatal(err)
	}
	home, dir, _, grant, detail := editableFixture(t)
	isolateDiscoveryEnvironment(t, home)
	readMemoryJSON[shared.Source](t, "native-access", "--grant", grant.ID, "--write")
	readMemoryJSON[any](t, "enable")
	page := readMemoryJSON[shared.NativePage](t, "native-list", "--grant", grant.ID)
	if len(page.Items) != 1 {
		t.Fatal("missing fixture document")
	}
	hits := readHistoryJSON[history.Results](t, "search", "导出格式", "--agent", "codex")
	if len(hits.Sessions) != 1 {
		t.Fatal("missing history reference")
	}
	sub := strings.NewReplacer("<grant>", grant.ID, "<ref>", page.Items[0].Ref, "<session>", hits.Sessions[0].Ref, "<version>", detail.Version)
	cs := mcpClient(t, home, dir, "2025-11-25", "--memory", "--suggest", "--discover", "--native-write")
	remaining := memoryMCPNames(t, cs)
	example := regexp.MustCompile("`pro-memory memory ([^`]+)`")
	params := regexp.MustCompile("`(\\{[^`]*\\})`")
	word := regexp.MustCompile(`"[^"]*"|\S+`)
	for _, line := range strings.Split(sub.Replace(string(doc)), "\n") {
		match := example.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		args := word.FindAllString(match[1], -1)
		for i, arg := range args {
			args[i] = strings.Trim(arg, `"`)
		}
		name := "memory_" + strings.ReplaceAll(args[0], "-", "_")
		if !remaining[name] || !strings.Contains(line, "`"+name+"`") {
			t.Fatalf("unregistered tool %q", name)
		}
		var in toolArgs
		jsonArgs := params.FindStringSubmatch(line)
		if jsonArgs == nil || json.Unmarshal([]byte(jsonArgs[1]), &in) != nil {
			t.Fatalf("missing MCP example for %s", name)
		}
		var remote any
		callHistory(t, cs, name, in, &remote)
		raw, err := runMemoryCLI(t, args...)
		var local any
		if err != nil || json.Unmarshal([]byte(raw), &local) != nil || strings.Contains(raw, "PRIVATE") || strings.Contains(raw, "syntheticCredential") {
			t.Fatalf("unsafe or inconsistent example for %s: %v", name, err)
		}
		if name == "memory_native_edit" {
			// Confirmations belong to the individual preview. Compare all other fields.
			for _, result := range []any{local, remote} {
				row := result.(map[string]any)
				if token, ok := row["confirm"].(string); !ok || token == "" || row["applied"] != false {
					t.Fatal("skill example did not stop after preview")
				}
				delete(row, "confirm")
			}
		}
		if !reflect.DeepEqual(local, remote) {
			t.Fatalf("inconsistent example for %s", name)
		}
		delete(remaining, name)
	}
	if len(remaining) != 0 {
		t.Fatalf("missing examples: %v", remaining)
	}
	if q := readMemoryJSON[shared.ProposalPage](t, "proposals"); q.Total != 1 {
		t.Fatal("two interfaces produced duplicate proposals")
	}
}
