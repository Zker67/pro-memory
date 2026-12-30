package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/shell"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/egoist/mygo/ui"
)

// This opt-in wall-clock probe runs through the shell, including async loads.
// A frame timestamp is not a GPU presentation time. Keep the first observation
// separate from the 20 warm repetitions. Run alone, without parallel builds.
func TestNativeWorkbenchLatency(t *testing.T) {
	if os.Getenv("PRO_MEMORY_NATIVE_TIMING") != "1" {
		t.Skip("set PRO_MEMORY_NATIVE_TIMING=1 to measure preview interactions")
	}
	root := t.TempDir()
	svc := openPreview(root, true)
	defer svc.Close()
	api, err := svc.Shared(filepath.Join(root, "workspace", "alpha"))
	if err != nil {
		t.Fatal(err)
	}
	m := model.New(svc, filepath.Join(root, "prefs"))
	m.Scope.Set(api.ProjectKey())
	m.Mode.Set(theme.ModeLight)
	m.Page.Set(model.PageHistory)
	tt := ui.NewTester(func() { shell.View(m) }, 1320, 820)
	defer tt.Close()
	wait := func(label string) {
		t.Helper()
		deadline := time.Now().Add(7 * time.Second)
		for {
			if _, ok := tt.Find(label); ok || tt.HasText(label) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("missing %q in %q", label, tt.Texts())
			}
			time.Sleep(time.Millisecond)
			tt.Frame()
		}
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	obs := map[string][]float64{}
	track := func(item string, ts time.Time) {
		obs[item] = append(obs[item], float64(time.Since(ts))/1e6)
	}
	wait("如何在导出时保留原始时间？")
	for range 21 {
		ts := time.Now()
		click("原生记忆")
		track("feedback", ts)
		wait("时区与日期字段约定")
		track("first", ts)
		tt.Advance(350 * time.Millisecond)
		ts = time.Now()
		click("时区与日期字段约定")
		wait("复制本段")
		track("open", ts)
		tt.Key(0, ui.KeyEscape)
		wait("选择一条查看详情")
		wait("40 / ")
		ts = time.Now()
		click("加载更多")
		wait("80 / ")
		track("second", ts)
		if err := tt.Focus("搜索原生记忆"); err != nil {
			t.Fatal(err)
		}
		tt.Type("末段定位成功")
		ts = time.Now()
		tt.Key(0, ui.KeyEnter)
		wait("核对阅读位置是否保留")
		track("search", ts)
		click("清除检索")
		wait("时区与日期字段约定")
		click("会话")
		wait("如何在导出时保留原始时间？")
	}
	for metric, n := range obs {
		warm := n[1:]
		slices.Sort(warm)
		t.Logf("%s first=%.2f p50=%.2f p95=%.2f max=%.2f ms n=%d", metric, n[0], warm[9], warm[18], warm[19], len(warm))
	}
}
