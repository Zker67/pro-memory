package history

import (
	"testing"
	"time"

	"github.com/Zker67/pro-memory/pkg/app"
)

func TestCalendarGroupsFollowSortAndLocalMidnight(t *testing.T) {
	// Thursday, in a timezone where local midnight is the previous UTC day.
	today := startOfDay(time.Date(2026, 1, 8, 12, 0, 0, 0, time.FixedZone("UTC+8", 8*3600)))
	ts := func(days int) int64 { return today.AddDate(0, 0, days).Unix() }
	rows := []app.HistoryThread{
		{Pinned: true, LastTS: ts(-30)},
		{Pinned: true, LastTS: ts(-31)},
		{LastTS: ts(1), FirstTS: ts(-1)},
		{LastTS: ts(0), FirstTS: ts(-2)},
		{LastTS: ts(0) - 1},
		{LastTS: ts(-3)},
		{LastTS: ts(-4)},
		{LastTS: ts(-8)},
		{},
	}
	for i, want := range []string{"置顶", "", "今天", "", "昨天", "本周", "1 月", "2025 年 12 月", "日期未知"} {
		if got := headingAt(rows, i, "", false, today); got != want {
			t.Errorf("row %d: got %q, want %q", i, got, want)
		}
		if headingAt(rows, i, "", true, today) != "" || headingAt(rows, i, "messages", false, today) != "" {
			t.Errorf("ascending or message-count order grouped at row %d", i)
		}
	}
	if headingAt(rows[3:], 0, "", false, today) != "今天" {
		t.Fatal("first visible day disappeared at page boundary")
	}
	if headingAt(rows, 3, "created", false, today) != "本周" {
		t.Fatal("created order used the last message timestamp")
	}
	if headingAt(rows, 3, "", false, today.AddDate(0, 0, 1)) != "昨天" {
		t.Fatal("midnight did not move today's sessions to yesterday")
	}
	monday := today.AddDate(0, 0, -3)
	if calendarLabel(rows[6], "", monday) != "昨天" {
		t.Fatal("yesterday must cross the start of a new week")
	}
}
