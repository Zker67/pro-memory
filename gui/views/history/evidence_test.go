package history_test

import (
	"testing"

	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/uitest"
	"github.com/Zker67/pro-memory/pkg/app"
)

func TestMessageEvidenceRoundTrip(t *testing.T) {
	f := sample(t)
	svc, err := f.Svc.Shared(f.Alpha.Root)
	if err != nil {
		t.Fatal(err)
	}
	hits, err := svc.Find(t.Context(), app.SharedFindInput{Source: "history", Query: "导出时保留原始时间", Limit: 1})
	if err != nil || len(hits.Items) != 1 {
		t.Fatalf("history matches %d: %v", len(hits.Items), err)
	}
	hit := hits.Items[0]
	tt := mount(t, f, 1440, 860)
	f.Model.Navigate(model.Target{Page: model.PageHistory, Item: hit.Session, MessageID: hit.MessageID, CharOffset: 3})
	check(t, tt, "原话定位 · 从第 4 字开始", "导出时保留原始时间？")
	click(t, tt, "查看整条消息")
	check(t, tt, "如何在导出时保留原始时间？")
	click(t, tt, "查看消息关联记忆")
	nav := f.Model.Nav.Peek()
	if nav.Page != model.PageMemories || nav.View != "history-evidence" || nav.Item != hit.Session || nav.Project != f.Alpha.Key || nav.MessageID != hit.MessageID || nav.MessageID == 0 {
		t.Fatal("wrong evidence target")
	}
}

func TestNewSearchReplacesQuotedPassage(t *testing.T) {
	f := sample(t)
	api, err := f.Svc.Shared(f.Alpha.Root)
	if err != nil {
		t.Fatal(err)
	}
	page, err := api.Find(t.Context(), app.SharedFindInput{Source: "history", Query: "保留原始时间？", Limit: 1})
	if err != nil || len(page.Items) != 1 {
		t.Fatal("missing test message", err)
	}
	hit := page.Items[0]
	tt := mount(t, f, 920, 600)
	f.Model.Navigate(model.Target{Page: model.PageHistory, Item: hit.Session, MessageID: hit.MessageID, CharOffset: 3})
	check(t, tt, "原话定位 · 从第 4 字开始", "导出时保留原始时间？")
	if err := tt.Focus("在会话中查找"); err != nil {
		t.Fatal(err)
	}
	tt.Type("如何在")
	uitest.Settle(tt)
	check(t, tt, "1 / 1", "如何在导出时保留原始时间？")
	if tt.HasText("原话定位") {
		t.Fatal("previous cropped passage masks the current in-session match")
	}
}
