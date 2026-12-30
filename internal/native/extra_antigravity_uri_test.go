package native

import (
	"encoding/json"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

func TestAntigravityWorkspaceURIs(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "App 甲")
	local := url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(dir), "/")}
	asJSON := func(list ...string) string {
		raw, err := json.Marshal(list)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	if got := antigravityDirectory(asJSON(local.String())); got != dir {
		t.Fatalf("decoded path mismatch: %q", got)
	}
	for _, bad := range []string{"", "relative", "https://host/work", "file://server/share", "file:////server/share", "file:///", "file:relative", local.String() + "?key=ignored", local.String() + "#part", local.String() + "%00", "file://user@server/data", local.String() + "%5cother"} {
		if got := antigravityDirectory(asJSON(local.String(), bad)); got != "" {
			t.Errorf("mixed valid and invalid URI was accepted: %q", bad)
		}
	}
}
