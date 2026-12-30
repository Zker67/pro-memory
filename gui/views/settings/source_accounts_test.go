package settings

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/Zker67/pro-memory/gui/uitest"
)

func TestAccountDirectoryDraftAndRevocation(t *testing.T) {
	f := uitest.New(t)
	dir := filepath.Join(f.Root, "personal, account", "projects")
	other := filepath.Join(f.Root, "team", "projects")
	old := pickSourceDir
	next := dir
	pickSourceDir = func(host string) (string, error) {
		if host != "Claude Code" {
			t.Fatal(host)
		}
		return next, nil
	}
	t.Cleanup(func() { pickSourceDir = old })
	tt := sourceDialog(t, f, 1160, 800)
	f.Model.OpenSourceSettings("claude")
	uitest.Settle(tt)
	const add = "添加 Claude Code 账号目录"
	clickOK(t, tt, add)
	if !tt.HasText("待保存") || len(f.Svc.Config().Collector.ActiveRoots()) != 0 {
		t.Fatal("picker bypassed save")
	}
	clickOK(t, tt, add)
	if tt.HasText("移除 Claude Code 账号目录 2") {
		t.Fatal("duplicate account accepted")
	}
	next = other
	clickOK(t, tt, add)
	clickOK(t, tt, "保存设置")
	if got := f.Svc.Config().Collector.ExtraRoots["claude"]; !slices.Equal(got, []string{dir, other}) {
		t.Fatal(got)
	}
	if !tt.HasText("1 个来源 · 2 个目录") || !tt.HasText("待检查") {
		t.Fatal(tt.Texts())
	}
	clickOK(t, tt, "移除 Claude Code 账号目录 1")
	if len(f.Svc.Config().Collector.ActiveRoots()) != 2 {
		t.Fatal("draft removal changed grant")
	}
	clickOK(t, tt, "还原")
	expectSourceText(t, tt, "移除 Claude Code 账号目录 2")
	clickOK(t, tt, "移除 Claude Code 账号目录 1")
	clickOK(t, tt, "保存设置")
	if got := f.Svc.Config().Collector.ExtraRoots["claude"]; !slices.Equal(got, []string{other}) {
		t.Fatal(got)
	}
	clickOK(t, tt, "移除 Claude Code 账号目录 1")
	expectSourceText(t, tt, "待移除")
	clickOK(t, tt, "保存设置")
	if len(f.Svc.Config().Collector.ActiveRoots()) != 0 {
		t.Fatal("last grant retained")
	}
	if len(tt.Untracked()) > 0 || len(tt.StaticEffects()) > 0 {
		t.Fatalf("reactive UI issues: %v %v", tt.Untracked(), tt.StaticEffects())
	}
}
