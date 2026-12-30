package history

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

func startOfDay(now time.Time) time.Time {
	y, m, d := now.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, now.Location())
}

// One timer for the list, not for each row. A date change only moves the
// headings; it mustn't refetch the transcript or change the selection.
func localCalendar(c *ui.Context) *ui.Signal[time.Time] {
	now := time.Now()
	day := ui.NewSignal(startOfDay(now))
	var cancel func()
	var schedule func(time.Time)
	schedule = func(now time.Time) {
		next := startOfDay(now).AddDate(0, 0, 1)
		cancel = c.After(next.Sub(now), func() {
			now := time.Now()
			day.Set(startOfDay(now))
			schedule(now)
		})
	}
	schedule(now)
	ui.OnCleanup(func() { cancel() })
	return day
}

func sessionTime(t app.HistoryThread, sort string) int64 {
	if sort == "created" {
		return t.FirstTS
	}
	return t.LastTS
}

// Use local calendar boundaries, including a Monday week start. Subtracting
// 24-hour intervals would group the wrong dates around daylight saving time.
func calendarLabel(t app.HistoryThread, sort string, today time.Time) string {
	if t.Pinned {
		return "置顶"
	}
	ts := sessionTime(t, sort)
	if ts <= 0 {
		return "日期未知"
	}
	date := time.Unix(ts, 0).In(today.Location())
	switch {
	case !date.Before(today):
		return "今天"
	case !date.Before(today.AddDate(0, 0, -1)):
		return "昨天"
	case !date.Before(today.AddDate(0, 0, -(int(today.Weekday())+6)%7)):
		return "本周"
	case date.Year() == today.Year():
		return fmt.Sprintf("%d 月", date.Month())
	default:
		return fmt.Sprintf("%d 年 %d 月", date.Year(), date.Month())
	}
}

// At a page boundary repeat the heading even if the previous page ended
// in the same group. Index is page-relative and follows reordering in place.
func headingAt(rows []app.HistoryThread, index int, sort string, asc bool, today time.Time) string {
	if asc || sort == "messages" || index < 0 || index >= len(rows) {
		return ""
	}
	label := calendarLabel(rows[index], sort, today)
	if index > 0 && label == calendarLabel(rows[index-1], sort, today) {
		return ""
	}
	return label
}

func (p *page) groupHeading(r ui.ListRow, day *ui.Signal[time.Time]) {
	heading := ui.NewMemo(func() string {
		return headingAt(p.list.Get().Threads, r.Index(), p.sort.Get(), p.asc.Get(), day.Get())
	})
	ui.Show(func() bool { return heading.Get() != "" }, func() {
		ui.Row().Style(kit.Line, s.Height(26), s.Padding(0, 14), s.Background(theme.Sheet), s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.Line)).Children(func() {
			ui.Text(heading.Get).Style(kit.Label, s.TextColor(theme.InkMuted))
		})
	})
}
