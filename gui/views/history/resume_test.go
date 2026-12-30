package history_test

import (
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/gui/uitest"
	"github.com/egoist/mygo/ui"
)

// The only executable in this synthetic PATH is an inert placeholder.
// Exercise selection, cancellation and stale confirmation without launching it.
func TestHistoryResumeChoice(t *testing.T) {
	f := sample(t)
	fake := t.TempDir()
	for k, v := range map[string]string{"HOME": f.Root, "USERPROFILE": f.Root, "CODEX_HOME": "", "PATH": fake, "LOCALAPPDATA": fake, "ProgramFiles": fake, "ProgramFiles(x86)": fake} {
		t.Setenv(k, v)
	}
	for _, name := range []string{"cursor", "codex"} {
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		if err := os.WriteFile(filepath.Join(fake, name), nil, 0700); err != nil {
			t.Fatal(err)
		}
	}
	tt := mount(t, f, 1240, 760)
	check(t, tt, "25–40 / 40")
	until := func(done func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !done() {
			if time.Now().After(deadline) {
				t.Fatal("resume action unavailable")
			}
			uitest.Settle(tt)
		}
	}
	until(func() bool { return tt.Click("选择续聊方式") == nil })
	check(t, tt, "确认打开", "Cursor", "codex resume studio")
	uitest.Settle(tt)
	if dir := os.Getenv("PRO_MEMORY_HISTORY_PREVIEW"); dir != "" {
		file, err := os.Create(filepath.Join(dir, "history-resume.png"))
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if err := png.Encode(file, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
	click(t, tt, "Cursor")
	tt.Key(0, ui.KeyEscape)
	uitest.Settle(tt)
	if tt.HasExactText("确认打开") {
		t.Fatal("resume dialog stayed open")
	}
	click(t, tt, "选择续聊方式")
	check(t, tt, "codex resume studio")
	click(t, tt, "复制续聊命令")
	until(func() bool { return tt.Clipboard() == "codex resume studio" })
	click(t, tt, "选择续聊方式")
	check(t, tt, "codex resume studio")
	click(t, tt, "Cursor")
	path := filepath.Join(f.Root, ".codex", "sessions", "studio.jsonl")
	if err := os.Rename(path, path+".moved"); err != nil {
		t.Fatal(err)
	}
	click(t, tt, "确认打开")
	check(t, tt, "无法打开，请检查来源和客户端后重试")
}
