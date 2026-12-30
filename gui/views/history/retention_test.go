package history

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

func TestRetentionInReaderHeader(t *testing.T) {
	const warning = "Claude Code 原文件最早于 2027-01-05 清理（按默认 30 天估算，实际期限以客户端设置为准）。"
	var p *page
	tt := ui.NewTester(func() {
		c := ui.Current()
		theme.Apply(c, theme.ModeSystem)
		kit.Install(c)
		p = &page{
			c: c, m: &model.Model{Projects: ui.NewSignalFunc([]app.ProjectInfo{}, nil)},
			selected: ui.NewSignal(app.HistoryThread{Host: "claude@secondary", Session: "one", Title: "临近清理的会话"}),
			actions:  ui.NewSignal(app.HistoryActions{}), raw: ui.NewSignal(false), full: ui.NewSignal(false),
			prompts: ui.NewSignal(false), within: ui.NewSignal(""), saving: ui.NewSignal(false),
			reading: ui.NewSignal(false), readErr: ui.NewSignal(false), text: ui.NewSignalFunc(app.Transcript{}, nil),
		}
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(p.header)
	}, 860, 520)
	defer tt.Close()
	tt.Advance(time.Second)
	if tt.HasText(warning) {
		t.Fatal("warning appeared before source check")
	}
	p.setActions(app.HistoryActions{SourceStatus: "原始文件可用", RetentionWarning: warning}, nil)
	for _, width := range []float32{860, 360} {
		tt.Resize(width, 520)
		tt.Advance(time.Second)
		if !tt.HasExactText(warning) {
			t.Fatalf("reader must show the notice without opening a menu: %q", tt.Texts())
		}
		if box, ok := tt.Find(warning); !ok || box.X < 0 || box.X+box.W > width || box.Y+box.H > 520 {
			t.Fatalf("warning outside reader at %v: %+v", width, box)
		}
	}
	p.selected.Set(app.HistoryThread{Host: "claude", Session: "two", Title: "另一会话"})
	p.setActions(app.HistoryActions{SourceStatus: "原始文件可用"}, nil)
	tt.Advance(time.Second)
	if tt.HasText(warning) || !tt.HasExactText("另一会话") {
		t.Fatal("warning survived a change of selected session")
	}
}
