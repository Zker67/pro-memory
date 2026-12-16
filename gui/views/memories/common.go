// Package memories is the memory page, a workbench after Kioku's: on the left what to look at (every
// memory, the session-start documents — the global profile, each project's notes, the boot index —,
// the facts recalled on demand, the recycle bin) and the projects to narrow it to; in the middle the
// list, filtered, sorted and chosen in batches; on the right the chosen item, read and edited in place,
// with its history.
package memories

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"

	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

// CategoryNames are the facts' categories as shown.
var CategoryNames = map[string]string{
	"decision": "决策", "pitfall": "踩坑", "workflow": "流程", "preference": "偏好", "planned": "计划", "fact": "事实",
}

// CategoryName is how a category is shown.
func CategoryName(c string) string {
	if n, ok := CategoryNames[c]; ok {
		return n
	}
	return c
}

// categoryKey is the category shown as name.
func categoryKey(name string) string {
	for k, v := range CategoryNames {
		if v == name {
			return k
		}
	}
	return name
}

// categoryIcon is a category's icon.
func categoryIcon(c string) string {
	switch c {
	case "decision":
		return "GitMerge"
	case "pitfall":
		return "TriangleAlert"
	case "workflow":
		return "ListChecks"
	case "preference":
		return "Sparkles"
	case "planned":
		return "CalendarClock"
	}
	return "Hash"
}

func categoryTone(c string) s.Color {
	switch c {
	case "pitfall":
		return theme.Danger
	case "planned":
		return theme.Warning
	}
	return theme.InkSoft
}

// Views of the memory page's navigation.
const (
	viewAll     = "all"
	viewBoot    = "boot"
	viewProfile = "boot:profile"
	viewNotes   = "boot:notes"
	viewIndex   = "boot:index"
	viewRecall  = "recall"
	viewTrash   = "trash"
)

var viewNames = map[string]string{
	viewAll: "全部记忆", viewBoot: "开场常驻", viewProfile: "全局档案", viewNotes: "项目笔记", viewIndex: "开场索引",
	viewRecall: "按需召回", viewTrash: "回收站",
}

func isBoot(view string) bool { return view == viewBoot || strings.HasPrefix(view, "boot:") }

// factView is the facts' view a navigation view lists ("" for none: the boot views list documents).
func factView(view string) string {
	switch view {
	case viewAll:
		return app.ViewAll
	case viewRecall:
		return app.ViewRecall
	case viewTrash:
		return app.ViewTrash
	}
	return ""
}

// Document kinds.
const (
	docProfile = "profile"
	docNotes   = "notes"
	docIndex   = "index"
)

// item is a row of the list: a session-start document or a fact.
type item struct {
	Key   string // model.DocProfile, model.DocNotes+key, model.DocIndex+key, or factKey(id)
	Doc   string // docProfile, docNotes, docIndex, or "" for a fact
	Scope string // the document's scope: app.GlobalKey or a project key
	Name  string // the document's title
	Fact  app.Fact
	// Lines, Bytes and their caps measure a document.
	Lines, Bytes, MaxLines, MaxBytes int
	Content                          string
}

func factKey(id string) string { return "fact:" + id }

// factID is the fact id of an item key ("" for a document).
func factID(key string) string {
	if id, ok := strings.CutPrefix(key, "fact:"); ok {
		return id
	}
	return ""
}

// docItemKey is the key of the document doc of scope.
func docItemKey(doc, scope string) string {
	switch doc {
	case docProfile:
		return model.DocProfile
	case docNotes:
		return model.DocNotes + scope
	}
	return model.DocIndex + scope
}

// parseDocKey splits a document key into its kind and scope.
func parseDocKey(key string) (doc, scope string, ok bool) {
	switch {
	case key == model.DocProfile:
		return docProfile, app.GlobalKey, true
	case strings.HasPrefix(key, model.DocNotes):
		return docNotes, key[len(model.DocNotes):], true
	case strings.HasPrefix(key, model.DocIndex):
		return docIndex, key[len(model.DocIndex):], true
	}
	return "", "", false
}

// scopeOf is a fact's scope key: its project, or the global profile.
func scopeOf(f app.Fact) string {
	if f.Scope == "global" || f.ProjectKey == "" {
		return app.GlobalKey
	}
	return f.ProjectKey
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// ago writes a unix time as how long ago it was.
func ago(unix int64) string {
	if unix <= 0 {
		return "从未"
	}
	d := time.Since(time.Unix(unix, 0))
	switch {
	case d < time.Minute:
		return "刚刚"
	case d < time.Hour:
		return fmt.Sprintf("%d 分钟前", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d 小时前", int(d.Hours()))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%d 天前", int(d.Hours()/24))
	}
	return time.Unix(unix, 0).Format("2006-01-02")
}

// sourceName is how a fact's source is shown.
func sourceName(src string) string {
	switch src {
	case "manual":
		return "手动"
	case "manual_edit":
		return "手动编辑"
	case "legacy_ai_memory":
		return "旧版导入"
	case "", "sync", "consolidator", "llm":
		return "整理"
	}
	if strings.Contains(src, "tidy") {
		return "瘦身整理"
	}
	return "整理"
}

func runes(s string) int { return utf8.RuneCountInString(strings.TrimSpace(s)) }

func kib(n int) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f KB", float64(n)/1024)
}

// headings lists a Markdown document's level-2 headings.
func headings(md string) []string {
	var out []string
	for line := range strings.SplitSeq(md, "\n") {
		if h, ok := strings.CutPrefix(strings.TrimSpace(line), "## "); ok {
			out = append(out, strings.TrimSpace(h))
		}
	}
	return out
}

// sections splits a Markdown document at its level-2 headings: the part before the first, then one
// part per heading (starting with it).
func sections(md string) []string {
	var out []string
	var cur []string
	for line := range strings.SplitSeq(md, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "## ") && len(cur) > 0 {
			out = append(out, strings.Join(cur, "\n"))
			cur = nil
		}
		cur = append(cur, line)
	}
	if len(cur) > 0 {
		out = append(out, strings.Join(cur, "\n"))
	}
	return out
}
