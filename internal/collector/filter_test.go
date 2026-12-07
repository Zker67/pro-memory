package collector

import (
	"strings"
	"testing"
)

func TestCleanForConsolidation(t *testing.T) {
	if _, ok := CleanForConsolidation("tool", "huge json output from tool call"); ok {
		t.Fatalf("expected tool role to be skipped")
	}
	if _, ok := CleanForConsolidation("user", "好的，继续"); ok {
		t.Fatalf("expected short confirmation chatter to be skipped")
	}
	if _, ok := CleanForConsolidation("user", "ok thanks!"); ok {
		t.Fatalf("expected english filler chatter to be skipped")
	}
	if _, ok := CleanForConsolidation("user", "<environment_context><cwd>/tmp</cwd></environment_context>"); ok {
		t.Fatalf("expected XML host wrapper recorded as user role to be skipped")
	}
	if _, ok := CleanForConsolidation("user", "The following is a <SYSTEM_MESSAGE>\ninternal task notice"); ok {
		t.Fatalf("expected SYSTEM_MESSAGE wrapper to be skipped")
	}

	longCode := "决定把端口固定在 8080。\n```go\n" + strings.Repeat("fmt.Println(\"line\")\n", 15) + "```\n请记住这个约定。"
	cleaned, ok := CleanForConsolidation("user", longCode)
	if !ok {
		t.Fatalf("expected substantive message with code block to pass")
	}
	if !strings.Contains(cleaned, "[code block omitted]") {
		t.Fatalf("expected long code block to be folded, got: %s", cleaned)
	}
	if !strings.Contains(cleaned, "8080") {
		t.Fatalf("expected decision text to be preserved, got: %s", cleaned)
	}
}
