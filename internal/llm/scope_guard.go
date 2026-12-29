package llm

import (
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/Zker67/pro-memory/internal/collector"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

// Keep validation off the hook path, including regexp compilation.
var schedulePattern = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`(?i)(?:^|[^\d.])(?:[01]?\d|2[0-3])[:：][0-5]\d(?:$|[^\d])|\d{1,2}月\d{1,2}[号日]|\d{4}-\d\d-\d\d|(?:上午|下午|晚上|早上|中午|明早|明晚|今晚|定在|安排在)[零一二三四五六七八九十两\d]+点|[零一二三四五六七八九十两\d]+点(?:半|[零一二三四五六七八九十\d]+分)|凌晨|定时执行|定时升级|\b\d{1,2}\s*(am|pm)\b`)
})

func containsPhrase(s string, phrases ...string) bool {
	s = strings.ToLower(s)
	for _, p := range phrases {
		if strings.Contains(s, p) {
			return true
		}
	}
	return false
}

func explicitCorrection(s string) bool {
	return containsPhrase(s, "撤销", "取消之前", "忘掉", "忘记之前", "删掉这条", "删除这条", "记错", "记忆有误", "更正", "纠正", "不再适用", "不是全局", "不是所有", "仅适用于", "只适用于", "只针对", "no longer", "revoke", "forget the", "not a global", "only applies to") ||
		(universal(s) && containsPhrase(s, "改为", "改成", "replace the"))
}

func sameTopic(old, quote string) bool {
	tokens := store.DedupTokens(old)
	for t := range store.DedupTokens(quote) {
		if tokens[t] && !containsPhrase(" 全局 所有 项目 之前 以后 用户 偏好 默认 使用 记忆 要求 执行 限于 只在 适用 平时 任务 the for global projects project always only use default ", " "+t+" ") {
			return true
		}
	}
	return false
}

// Old profile bullets can outlive the recent-facts window. Include their IDs
// for explicit corrections, bounded to entries actually shown in this profile.
func (c *Consolidator) includeProfileCorrections(recent []store.Fact, profile string, msgs []collector.Message) []store.Fact {
	if profile == "" {
		return recent
	}
	var corrections []string
	for _, m := range msgs {
		if m.Role == "user" && explicitCorrection(m.Text) {
			corrections = append(corrections, m.Text)
		}
	}
	if len(corrections) == 0 {
		return recent
	}
	all, err := c.store.ListFacts(store.ScopeGlobal, "", store.StatusActive, 1000)
	if err != nil {
		return recent
	}
	var matching []store.Fact
	quoted := strings.Join(corrections, "\n")
	for _, f := range all {
		if store.WithoutGlobalProfileFacts(profile, []store.Fact{f}) != profile && sameTopic(f.Content, quoted) {
			matching = append(matching, f)
			if len(matching) >= 8 {
				break
			}
		}
	}
	recent, _ = mergeRelevantFacts(recent, nil, matching)
	return recent
}

type scopeGuard struct {
	c         *Consolidator
	proj      project.Identity
	plan      routingPlan
	shown     map[string]store.Fact
	userLines map[string]bool
	qualified map[string]bool
}

func newScopeGuard(c *Consolidator, proj project.Identity, msgs []collector.Message, plan routingPlan, groups ...[]store.Fact) *scopeGuard {
	g := &scopeGuard{c: c, proj: proj, plan: plan, shown: map[string]store.Fact{}, userLines: map[string]bool{}, qualified: map[string]bool{}}
	for _, fs := range append(groups, plan.RoutedFacts) {
		for _, f := range fs {
			if f.Scope == store.ScopeProject && f.ProjectKey != proj.Key && plan.AllowedByKey[f.ProjectKey].Key == "" {
				continue
			}
			g.shown[f.ID] = f
		}
	}
	// Never infer a speaker from "[agent/user]" in flattened text, imported
	// docs or recalled memory. Require a whole, short, unquoted user line.
	for _, m := range msgs {
		if m.Role != "user" || (m.Project.Key != "" && m.Project.Key != proj.Key) {
			continue
		}
		text, ok := collector.PrepareForConsolidation(m.Role, m.Text)
		if !ok || containsPhrase(text, "```", "[redacted]", "<instructions", "示例", "举例", "例如", "原文如下", "quoted text", "example:", "[assistant", "[user]", "\n>") {
			continue
		}
		for _, line := range strings.Split(text, "\n") {
			s := strings.TrimSpace(line)
			if s == "" || utf8.RuneCountInString(s) > store.MaxFactRunes || strings.ContainsAny(s, "<>“”「」\"?？") || strings.HasPrefix(s, "[") || strings.HasPrefix(s, "#") {
				continue
			}
			g.userLines[s] = true
			if limitedContext(text) || containsPhrase(text, "引用", "他写的", "他说", "不是全局", "并非全局", "不是所有", "仅适用于", "只适用于", "只针对", "only applies to", "not a global") {
				g.qualified[s] = true
			}
		}
	}
	return g
}

func limitedContext(s string) bool {
	return containsPhrase(s, "本次", "这次", "此次", "今晚", "今天", "明天", "一次性", "临时", "这回", "当次", "这轮", "本轮", "这批", "本批", "通宵", "截至", "截止", "今天内", "仅限", "这个项目", "当前项目", "本项目", "此项目", "该项目", "这个仓库", "本仓库", "这里", "this time", "this task", "this project", "this repo", "tonight", "tomorrow", "one-off", "just once", "for now", "temporary")
}

func grantsAccess(s string) bool {
	if containsPhrase(s, "不得", "禁止", "不要", "不允许", "不能", "不授权", "未授权", "未经", "必须先", "不得擅自", "never ", "must not", "do not ", "don't ") {
		return false
	}
	return containsPhrase(s, "允许直接", "允许你", "允许最多", "已授权", "获准", "授权你", "授权了", "已同意", "同意访问", "无需授权", "不用确认", "无需确认", "免确认", "可直接删除", "直接删掉", "直接提交", "直接推送", "自动提交", "自动推送", "自动部署", "自行删除", "auto-deploy", "without approval", "permission to", "authorized to", "you may", "approved to") ||
		(containsPhrase(s, "允许", "可以", "同意", "批准", "授权", "自行", "无需", "不必") && containsPhrase(s, "推送", "访问", "读取", "删除", "上传", "部署", "安装", "发消息", "发送", "修改", "调用", "付费", "重启", "卸载", "提交"))
}

func oneOffSchedule(s string) bool {
	return schedulePattern().MatchString(s) && !containsPhrase(s, "每天", "每日", "每周", "每月", "每次", "工作日", "休息日", "daily", "weekly", "every day", "every week", "every time")
}

func universal(s string) bool {
	return containsPhrase(s, "所有项目", "全部项目", "各个项目", "任何项目", "跨项目", "所有仓库", "任何仓库", "全局偏好", "全局默认", "全局规则", "所有会话", "每个会话", "所有任务", "所有回复", "一律用", "我一直", "我只用", "任何时候", "all projects", "every project", "across projects", "all repositories", "all conversations", "global preference", "always reply", "always respond", "always use") ||
		(collaborationPreference(s) && containsPhrase(s, "默认", "一律", "始终", "以后都", "一直", "无论", "by default", "always"))
}

func collaborationPreference(s string) bool {
	return containsPhrase(s, "回复", "回答", "称呼我", "沟通", "简体中文", "繁体中文", "结论先行", "先说结论", "请叫我", "用中文", "respond", "reply", "call me", "answer in") &&
		!containsPhrase(s, "项目", "代码库", "仓库", "路径", "文件", "接口", "模型", "搜索", "通知", "群里", "发送", "文档", "执行", "部署", "删除", "提交", "推送", "升级", "权限", "project", "repo", "server", "deploy", "/", "\\", ":", "@")
}

func (g *scopeGuard) hasProject() bool {
	return g.proj.Key != "" && g.proj.Key != store.ScopeGlobal
}

// A model can select evidence but cannot rewrite its conditions. Retain a
// literal user preference, or keep a durable technical fact project-local.
func (g *scopeGuard) classify(p *FactProposal) bool {
	q := strings.TrimSpace(p.UserQuote)
	p.UserQuote = ""
	p.Content = strings.TrimSpace(p.Content)
	if p.Content == "" {
		return false
	}
	if q == "" {
		q = p.Content
	}
	verified := g.userLines[q]
	global := normalizeScope(p.Scope, g.proj.Key) == store.ScopeGlobal
	pref := normalizeCategory(p.Category) == "preference"
	// A technical capability ("the API can read files") is not a grant.
	rule := pref || normalizeCategory(p.Category) == "workflow"
	if (verified && grantsAccess(q)) || (grantsAccess(p.Content) && (global || rule || containsPhrase(p.Content, "授权", "同意", "批准", "允许你", "直接推送", "you may", "approved to"))) {
		return false
	}
	if verified && rule &&
		containsPhrase(q, "本次", "这次", "今晚", "今天", "明天", "临时", "这回", "这轮", "当次", "本轮", "一次性", "this time", "tonight", "this task", "just once") {
		return false
	}
	if !global && !rule && !containsPhrase(p.Content, "升级", "定时执行", "安排在", "schedule", "upgrade") {
		return true
	}
	if oneOffSchedule(p.Content) || (verified && oneOffSchedule(q)) {
		return false
	}
	if verified && !g.qualified[q] && global && universal(q) && normalizeCategory(p.Category) != "planned" && p.TargetProjectKey == "" {
		p.Scope, p.Content = store.ScopeGlobal, q
		return true
	}
	if verified && pref && !g.qualified[q] && collaborationPreference(q) && p.TargetProjectKey == "" && g.hasProject() {
		if g.c.store.HasIndependentPreference(g.proj.Key, q) {
			p.Scope, p.Content = store.ScopeGlobal, q
			return true
		}
		p.verifiedLocal = true
		p.Content = q
	}
	if !global {
		return true
	}
	if !g.hasProject() {
		return false
	}
	if rule {
		if !verified || (g.qualified[q] && !containsPhrase(q, "本项目", "这个项目", "该项目", "此项目", "仓库", "this project", "this repo")) {
			return false
		}
		p.Content = q
	}
	p.Scope = store.ScopeProject
	return true
}

// Use one decision for preview and apply. A rejected fact must not sneak
// back through a second model-written representation in this batch.
func (g *scopeGuard) filter(out *ConsolidationOutput, sum *ApplySummary, source string) {
	changed := false
	accept := func(p *FactProposal) bool {
		original, content := normalizeScope(p.Scope, g.proj.Key), p.Content
		if !g.classify(p) {
			sum.BlockedScope++
			return false
		}
		final := normalizeScope(p.Scope, g.proj.Key)
		if source == sourceIncrementalTranscript {
			key := ""
			if final == store.ScopeProject {
				key = g.proj.Key
				if t, ok := g.plan.AllowedByKey[strings.TrimSpace(p.TargetProjectKey)]; ok {
					key = t.Key
				}
			}
			_, hit := g.c.store.FindMatchingTombstone(final, key, p.Content, g.c.cfg.Sync.TombstoneDays)
			if !hit && original == store.ScopeGlobal && (final != original || content != p.Content) {
				_, hit = g.c.store.FindMatchingTombstone(store.ScopeGlobal, "", content, g.c.cfg.Sync.TombstoneDays)
			}
			if hit {
				sum.BlockedTombstones++
				return false
			}
		}
		if original == store.ScopeGlobal && p.Scope == store.ScopeProject {
			sum.NarrowedScope++
		}
		changed = changed || p.Content != content || original != normalizeScope(p.Scope, g.proj.Key)
		return true
	}
	adds := out.AddFacts[:0]
	for _, p := range out.AddFacts {
		if accept(&p) {
			adds = append(adds, p)
		}
	}
	out.AddFacts = adds
	supers := out.Supersede[:0]
	seen := map[string]bool{}
	for _, s := range out.Supersede {
		s.OldID = strings.TrimSpace(s.OldID)
		old, ok := g.shown[s.OldID]
		q := strings.TrimSpace(s.UserQuote)
		s.UserQuote = ""
		if !ok || seen[s.OldID] || (old.Scope == store.ScopeGlobal && !g.correctsGlobal(old, q)) {
			sum.BlockedScope++
			continue
		}
		if old.Scope == store.ScopeGlobal && (oneOffSchedule(q) || grantsAccess(q)) {
			// A correction can withdraw a bad rule even when its original
			// one-time instruction is not suitable as a replacement.
			s.Replacement = ""
		}
		if strings.TrimSpace(s.Replacement) != "" {
			p := FactProposal{Scope: s.Scope, Content: s.Replacement, Category: s.Category, TargetProjectKey: s.TargetProjectKey, UserQuote: q}
			if !accept(&p) {
				continue
			}
			sameOwner := old.Scope == normalizeScope(p.Scope, g.proj.Key) && (old.Scope == store.ScopeGlobal || old.ProjectKey == g.proj.Key && p.TargetProjectKey == "" || old.ProjectKey == p.TargetProjectKey)
			if sameOwner && strings.EqualFold(old.Content, p.Content) {
				continue
			}
			s.Scope, s.Replacement = p.Scope, p.Content
		}
		if old.Scope == store.ScopeGlobal {
			changed = true
		}
		supers = append(supers, s)
		seen[s.OldID] = true
	}
	out.Supersede = supers
	if changed || sum.BlockedScope > 0 || sum.BlockedTombstones > 0 {
		out.ProjectNotesMD = ""
		out.RoutedProjectNotesMD = nil
		if oneOffSchedule(out.ProjectSummary) || grantsAccess(out.ProjectSummary) {
			out.ProjectSummary = ""
		}
	}
}

func (g *scopeGuard) correctsGlobal(old store.Fact, q string) bool {
	if !g.userLines[q] || !explicitCorrection(q) || !sameTopic(old.Content, q) {
		return false
	}
	if limitedContext(q) && !containsPhrase(q, "撤销原", "撤销全局", "记错", "不是全局", "不是所有", "删除这条", "不再适用", "never global", "not a global") {
		return false
	}
	return true
}

func (g *scopeGuard) previewProfile(current string, out ConsolidationOutput) string {
	var retired, added []store.Fact
	add := func(scope, category, content string) {
		if normalizeScope(scope, g.proj.Key) == store.ScopeGlobal && content != "" {
			added = append(added, store.Fact{Scope: store.ScopeGlobal, Content: content, Category: normalizeCategory(category)})
		}
	}
	for _, s := range out.Supersede {
		if old := g.shown[s.OldID]; old.Scope == store.ScopeGlobal {
			retired = append(retired, old)
		}
		add(s.Scope, s.Category, s.Replacement)
	}
	for _, p := range out.AddFacts {
		add(p.Scope, p.Category, p.Content)
	}
	return store.PreviewGlobalProfileDelta(current, retired, added, g.c.cfg.Limits)
}
