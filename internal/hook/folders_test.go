package hook

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestFolderRulesSuppressAutomaticContext(t *testing.T) {
	home := t.TempDir()
	if _, err := store.WriteBoundedMarkdown(store.GlobalProfilePath(home), "# Global Profile\n- folder-test-marker", 20); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(home, "games")
	cwd := filepath.Join(root, "repo", "src")
	cfg := config.Default()
	cfg.Injection.TimeoutMS = 1500
	for _, mode := range []string{"history", "off"} {
		cfg.FolderRules = []config.FolderRule{{Path: root, Mode: mode, Recursive: true}}
		for _, host := range config.ValidHosts() {
			payload := map[string]any{"cwd": cwd, "prompt": "where is the project configuration?", "session_id": "folder-test"}
			if host == HostCursor {
				payload["cwd"] = home
				payload["workspace_roots"] = []string{cwd}
			}
			data, _ := json.Marshal(payload)
			for _, event := range []string{EventSessionStart, EventPrompt} {
				out, err := Execute(home, cfg, host, event, home, strings.NewReader(string(data)))
				if err != nil || string(out) != string(failOpenOutput(host, event)) {
					t.Errorf("%s %s %s: %s, %v", mode, host, event, out, err)
				}
			}
		}
	}
	cfg.FolderRules = append(cfg.FolderRules, config.FolderRule{Path: cwd, Mode: "normal"})
	out, err := Execute(home, cfg, HostCodex, EventSessionStart, cwd, strings.NewReader("{}"))
	if err != nil || !strings.Contains(string(out), "folder-test-marker") {
		t.Fatalf("nested exception: %s %v", out, err)
	}
}
