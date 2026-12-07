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

	// Paired IDE/host wrappers prepended to a real user prompt must be stripped while preserving the real question.
	ideWrapped := "<ide_opened_file>The user opened /src/app.go</ide_opened_file>\n<ide_selection>func main(){}</ide_selection>\n请把测试环境端口固定在 3020"
	cleanedIDE, ok := CleanForConsolidation("user", ideWrapped)
	if !ok {
		t.Fatalf("expected real user prompt after IDE XML wrappers to be preserved")
	}
	if strings.Contains(cleanedIDE, "ide_opened_file") || strings.Contains(cleanedIDE, "ide_selection") {
		t.Fatalf("expected IDE XML wrappers to be stripped, got: %s", cleanedIDE)
	}
	if !strings.Contains(cleanedIDE, "3020") {
		t.Fatalf("expected trailing user prompt to survive, got: %s", cleanedIDE)
	}

	// Standalone command stdout / task notifications must be dropped completely.
	if _, ok := CleanForConsolidation("user", "<local-command-stdout>Set model to sonnet</local-command-stdout>"); ok {
		t.Fatalf("expected standalone local-command-stdout to be skipped")
	}
	if _, ok := CleanForConsolidation("user", "<task-notification><status>completed</status></task-notification>"); ok {
		t.Fatalf("expected standalone task-notification to be skipped")
	}
}
