package config

import (
	"encoding/json"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestFolderRules(t *testing.T) {
	home := t.TempDir()
	base := filepath.Join(home, "游戏 开发")
	child := filepath.Join(base, "repo")
	sub := filepath.Join(child, "docs")
	raw, _ := json.Marshal([]map[string]any{
		{"path": sub, "mode": "normal", "recursive": false},
		{"path": base, "mode": "history"},
		{"path": child, "mode": "off"},
	})
	c := Default()
	if err := c.SetKey("folder_rules", string(raw)); err != nil {
		t.Fatal(err)
	}
	if err := Save(home, c); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}
	copied := loaded.Clone()
	copied.FolderRules[1].Mode = "off"
	uri := url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(child), "/")}
	cases := map[string]string{
		base: "history", base + "2": "normal", child: "off", sub: "normal",
		filepath.Join(sub, "deep"): "off", filepath.Join(base, "new", "src"): "history",
		home: "normal", "": "normal", uri.String(): "off",
	}
	if runtime.GOOS == "windows" {
		cases[`\\?\`+strings.ToUpper(child)] = "off"
		cases[strings.ToLower(filepath.ToSlash(child))] = "off"
	}
	for p, want := range cases {
		if got := loaded.FolderMode(p); got != want {
			t.Errorf("%q: got %q want %q", p, got, want)
		}
	}
	if err := loaded.SetKey("folder_rules", "[]"); err != nil || loaded.FolderMode(base) != "normal" {
		t.Fatalf("clear: %v", err)
	}
}

func TestFolderRuleValidation(t *testing.T) {
	c := Default()
	home := t.TempDir()
	c.FolderRules = []FolderRule{{Path: home, Mode: "history", Recursive: true}}
	p, _ := json.Marshal(home)
	for _, value := range []string{"null", `[{"path":"relative","mode":"off"}]`,
		`[{"path":` + string(p) + `,"mode":"unknown"}]`,
		`[{"path":` + string(p) + `,"mode":"off","recusive":false}]`,
		`[{"path":` + string(p) + `,"mode":"off"},{"path":` + string(p) + `,"mode":"normal"}]`} {
		if err := c.SetKey("folder_rules", value); err == nil || c.FolderMode(home) != "history" {
			t.Errorf("accepted invalid edit or changed previous settings: %s", value)
		}
	}
}
