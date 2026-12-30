package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInspectStandardSignalsAndEmptyDir(t *testing.T) {
	// 1) README + go.mod
	repoA := t.TempDir()
	_ = os.WriteFile(filepath.Join(repoA, "README.md"), []byte("# CoolTool\n\nA fast local build helper for Go services.\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repoA, "go.mod"), []byte("module github.com/example/cool-tool\n\ngo 1.26\n"), 0o644)
	hA := Inspect(repoA)
	if !strings.Contains(hA.Summary, "CoolTool") || !strings.Contains(hA.Summary, "fast local build helper") {
		t.Fatalf("unexpected README summary: %q", hA.Summary)
	}
	if !strings.Contains(strings.Join(hA.Aliases, ","), "cool-tool") {
		t.Fatalf("expected go.mod alias cool-tool, got %v", hA.Aliases)
	}

	// 2) No README, only docker-compose.yml (ops repo)
	repoB := t.TempDir()
	_ = os.WriteFile(filepath.Join(repoB, "docker-compose.yml"), []byte("services:\n  caddy:\n    image: caddy\n  bot:\n    image: node\n"), 0o644)
	hB := Inspect(repoB)
	if !strings.Contains(hB.Summary, "caddy") || !strings.Contains(hB.Summary, "bot") {
		t.Fatalf("expected compose services summary, got %q", hB.Summary)
	}

	// 3) No README, only package.json
	repoC := t.TempDir()
	_ = os.WriteFile(filepath.Join(repoC, "package.json"), []byte(`{"name":"my-widget","description":"Interactive desktop widget"}`), 0o644)
	hC := Inspect(repoC)
	if hC.Summary != "Interactive desktop widget" {
		t.Fatalf("expected package.json description, got %q", hC.Summary)
	}

	// 4) Completely empty folder -> stays honestly empty
	repoEmpty := t.TempDir()
	hEmpty := Inspect(repoEmpty)
	if hEmpty.Summary != "" {
		t.Fatalf("expected empty summary for empty dir, got %q", hEmpty.Summary)
	}
}

func TestScanSubprojectsSkipsReferencesUnlessExplicit(t *testing.T) {
	hub := t.TempDir()
	// Own project
	ownRepo := filepath.Join(hub, "my-app")
	_ = os.MkdirAll(filepath.Join(ownRepo, ".git"), 0o755)
	_ = os.WriteFile(filepath.Join(ownRepo, "README.md"), []byte("# MyApp\n\nPersonal app.\n"), 0o644)

	// Reference repo inside _reference/
	refDir := filepath.Join(hub, "_reference")
	extRepo := filepath.Join(refDir, "third-party-lib")
	_ = os.MkdirAll(filepath.Join(extRepo, ".git"), 0o755)
	_ = os.WriteFile(filepath.Join(extRepo, "README.md"), []byte("# ThirdPartyLib\n\nUpstream reference.\n"), 0o644)

	// Default scan on hub must only include my-app, skipping _reference
	ownList, err := ScanSubprojects(hub, ScanOptions{Role: RoleProject, MaxDepth: 2})
	if err != nil {
		t.Fatalf("ScanSubprojects default: %v", err)
	}
	if len(ownList) != 1 || ownList[0].Identity.Name != "my-app" || ownList[0].Role != RoleProject {
		t.Fatalf("expected only my-app as project, got %+v", ownList)
	}

	// Explicit reference scan on _reference registers third-party-lib as read-only reference
	refList, err := ScanSubprojects(refDir, ScanOptions{Role: RoleReference, MaxDepth: 2})
	if err != nil {
		t.Fatalf("ScanSubprojects reference: %v", err)
	}
	if len(refList) != 1 || refList[0].Identity.Name != "third-party-lib" || refList[0].Role != RoleReference {
		t.Fatalf("expected third-party-lib as reference, got %+v", refList)
	}
}

func TestIsSubPath(t *testing.T) {
	if !IsSubPath(`C:\Vibe_Coding\IndieArk`, `C:\Vibe_Coding\IndieArk\4-qa-agent`) {
		t.Fatal("expected child path to be inside parent")
	}
	if !IsSubPath(`/C:/Vibe_Coding/IndieArk`, `c:\Vibe_Coding\IndieArk\4-qa-agent`) {
		t.Fatal("expected URI-style and lowercase drive paths to match as subpath")
	}
	if IsSubPath(`C:\Vibe_Coding\IndieArk`, `C:\Vibe_Coding\IndieArk2\app`) {
		t.Fatal("sibling prefix must not be treated as subpath")
	}
	if IsSubPath(`C:\Vibe_Coding\IndieArk`, `C:\Vibe_Coding\IndieArk`) {
		t.Fatal("same path must not be treated as strict subpath")
	}
}

func TestResolveNormalizesWindowsURIAndDriveCase(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	base := Resolve(dir)

	// Simulate URI-style "/C:/..." and lowercase drive "c:\..." forms observed in Wake/Antigravity.
	slashForm := "/" + strings.ReplaceAll(dir, `\`, "/")
	uriForm := "file://" + slashForm
	lowerDrive := dir
	if len(lowerDrive) >= 2 && lowerDrive[1] == ':' {
		lowerDrive = strings.ToLower(lowerDrive[:1]) + lowerDrive[1:]
	}

	for _, variant := range []string{slashForm, uriForm, lowerDrive} {
		got := Resolve(variant)
		if got.Key != base.Key {
			t.Fatalf("variant %q produced mismatched key %q (want %q, root=%q vs %q)", variant, got.Key, base.Key, got.Root, base.Root)
		}
		if !strings.EqualFold(got.Root, base.Root) {
			t.Fatalf("variant %q produced mismatched root %q (want %q)", variant, got.Root, base.Root)
		}
	}
}

func TestExtractNumericPrefixAliases(t *testing.T) {
	cases := []struct {
		dir  string
		want string
	}{
		{"20045-information-dashboard", "information-dashboard,20045"},
		{"20041-qa-agent", "qa-agent,20041"},
		{"12-aigc-studio", "aigc-studio"},
		{"00000-model", "model"},
		{"20013-hot", "20013"},
		{"3-voicelab", "voicelab"},
		{"pro-memory", ""},
	}
	for _, tc := range cases {
		got := strings.Join(extractNumericPrefixAliases(tc.dir), ",")
		if got != tc.want {
			t.Fatalf("extractNumericPrefixAliases(%q) = %q, want %q", tc.dir, got, tc.want)
		}
	}
}

func TestIsEphemeralPath(t *testing.T) {
	ephemeral := []string{
		`C:\Users\Windows\AppData\Roaming\app.codeg\chat-sessions\2026-11-26\81c9b09ff2644560b0478a310242c09b`,
		`C:\Users\Windows\AppData\Roaming\app.codeg\chat-sessions\2026-11-30\a22a8f7261624d36bf857f90164fdf96`,
		`C:\1780886940345`,
		`/tmp`,
		os.TempDir(),
	}
	for _, p := range ephemeral {
		if !IsEphemeralPath(p) {
			t.Fatalf("expected %q to be detected as ephemeral", p)
		}
	}

	// Real named directories and git repositories must not be treated as ephemeral.
	ws := t.TempDir()
	realApp := filepath.Join(ws, "my-real-app")
	_ = os.MkdirAll(realApp, 0o755)
	if IsEphemeralPath(realApp) {
		t.Fatalf("expected named project dir %q NOT to be ephemeral", realApp)
	}
	gitNumeric := filepath.Join(ws, "1780886940345")
	_ = os.MkdirAll(filepath.Join(gitNumeric, ".git"), 0o755)
	if IsEphemeralPath(gitNumeric) {
		t.Fatalf("expected git repo %q NOT to be ephemeral", gitNumeric)
	}
}
