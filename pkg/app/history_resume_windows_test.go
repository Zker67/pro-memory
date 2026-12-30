package app

import (
	"strings"
	"testing"
)

func TestResumeWindowsLaunchGrammar(t *testing.T) {
	const path = `C:\Program Files\Agent\codex.cmd`
	params, err := terminalParams(path, "codex resume session.1-a")
	if err != nil || !strings.Contains(params, "'"+path+"' 'resume' 'session.1-a'") || !strings.Contains(params, "-NoProfile") {
		t.Fatal(params, err)
	}
	for _, s := range []string{"x &", "x;", "x\"", "x$(x)", "x|", "x%HOME%", "x'", "x\\", "x‘", "x\n;"} {
		if _, err := terminalParams(path, "codex resume "+s); err == nil {
			t.Error(s)
		}
	}
	for _, s := range []string{"bad'path", "a’b", "a‘b", "%x%", "c\n"} {
		if _, err := terminalParams(s, "codex resume a"); err == nil {
			t.Error(s)
		}
	}
}
