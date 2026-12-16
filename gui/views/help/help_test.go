package help

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/uitest"
)

func TestEveryTabRenders(t *testing.T) {
	f := uitest.New(t)
	f.Model.HelpOpen.Set(true)
	tt := ui.NewTester(func() { View(f.Model) }, 860, 640)
	tt.Advance(100 * time.Millisecond)
	for _, sec := range sections {
		if err := tt.Click(sec.label); err != nil {
			t.Fatal(err)
		}
		tt.Advance(50 * time.Millisecond)
		if !tt.HasText(sec.lead) {
			t.Fatalf("tab %s shows its lead: %q", sec.label, tt.Texts())
		}
	}
	if !tt.HasText("Ctrl K") || !tt.HasText("忽略或保留") {
		t.Fatalf("the shortcuts tab lists the keys: %q", tt.Texts())
	}
	if err := tt.Click("关闭"); err != nil {
		t.Fatal(err)
	}
	if f.Model.HelpOpen.Peek() {
		t.Fatal("the close button closes the guide")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked reads: %v", u)
	}
}
