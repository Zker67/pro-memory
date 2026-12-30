package version

import (
	"encoding/json"
	"os"
	"testing"
)

func TestDesktopAndCLIReleaseVersion(t *testing.T) {
	data, err := os.ReadFile("../../gui/mygo.json")
	if err != nil {
		t.Fatal(err)
	}
	var desktop struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &desktop); err != nil {
		t.Fatal(err)
	}
	if desktop.Version != CLI {
		t.Fatalf("desktop version %q differs from CLI and MCP version %q", desktop.Version, CLI)
	}
}
