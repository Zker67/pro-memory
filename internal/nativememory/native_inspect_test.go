package nativememory

import (
	"strings"
	"testing"
)

func TestInspectBoundToSanitizedDocument(t *testing.T) {
	root := t.TempDir()
	prefix := "# 项目\r\npassword=sample-secret\n\n~~~go\n# 代码注释\n~~~\n  ## 记录\n"
	text := prefix + strings.Repeat("文", 1800) + "🐻KEy 尾部\n<pro-memory-context>hidden</pro-memory-context>\n## 记录\nkey"
	g := Grant{ID: "sample", Agent: "codex", Path: writeFixture(t, root, "memories/MEMORY.md", text)}
	item := only(t, g, "")
	first, err := Read(t.Context(), g, item.Ref, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	inspect := func(q string) Inspection {
		t.Helper()
		v, err := Inspect(t.Context(), g, item.Ref, first.Version, q)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	outline := inspect("")
	if len(outline.Headings) != 3 || outline.Headings[1].Title != "记录" || outline.Headings[1].Level != 2 || outline.Headings[2].Title != "记录" {
		t.Fatal(outline)
	}
	for _, h := range outline.Headings {
		d, err := Read(t.Context(), g, item.Ref, h.Offset, 7)
		if err != nil || !strings.HasPrefix(strings.TrimSpace(d.Body), "#") {
			t.Fatal(h, d, err)
		}
	}
	if len(inspect("hidden").Hits) != 0 || len(inspect("sample-secret").Hits) != 0 {
		t.Fatal("read pre-redaction match")
	}
	hits := inspect("KEY").Hits
	if len(hits) != 2 || hits[0] < 1800 {
		t.Fatal(hits)
	}
	for i, h := range hits {
		d, err := Read(t.Context(), g, item.Ref, int(h), 3)
		if err != nil || !strings.EqualFold(d.Body, "key") {
			t.Fatal(i, d, err)
		}
	}
	writeFixture(t, root, "memories/MEMORY.md", "changed\n# 新标题")
	if _, err := Inspect(t.Context(), g, item.Ref, first.Version, ""); err == nil {
		t.Fatal("accepted changed document")
	}
	if _, err := Inspect(t.Context(), g, item.Ref, "", ""); err == nil {
		t.Fatal("accepted unknown document version")
	}
}
