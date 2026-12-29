package llm

import (
	"regexp"
	"strings"
	"sync"

	"github.com/Zker67/pro-memory/internal/store"
)

// Evaluate polarity per clause. A prohibition on a different target cannot
// cancel a grant, and requiring approval is not itself approval.
type permissionSignals struct {
	grant, restriction, temporary bool
	possibleAction                string // "can read" could also describe a software capability
}

var splitPermissionClauses = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`(?i)[，,。；;！!\n]+|\.\s+|但是?|不过|然而|\bbut\b|\bhowever\b`)
})

var countedPermission = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`(?:批准|允许|同意|授权|准许).{0,32}?[一二三四五六七八九十两0-9]+\s*次`)
})

func timeLimited(s string) bool {
	return containsPhrase(s, "本次", "这次", "此次", "这一次", "这回", "仅此一次", "只此一次", "仅一次", "一次性", "这轮", "本轮", "当次", "临时", "限时", "今晚", "今天", "明天", "本批", "这批", "任务结束", "任务完成后到期", "this time", "this task", "this run", "just once", "only once", "one-off", "one-time", "temporary", "temporarily", "for now", "tonight")
}

func approvalCondition(c string) bool {
	return containsPhrase(c, "未经", "未获", "需先", "须先", "需要先", "只有", "除非", "才允许", "才能", "方可", "前需", "先征得", "先获", "要获得", "须经", "需经", "须得到", "需要批准", "需要授权", "需明确授权", "授权后", "同意后", "批准后", "only if", "only after", "unless", "require approval", "requires approval", "must first", "without explicit approval")
}

func restriction(c string) bool {
	return approvalCondition(c) || containsPhrase(c, "不得", "禁止", "不要", "不允许", "不能", "不授权", "未授权", "不批准", "严禁", "不可", "不准", "别碰", "只读", "不许", "不可以", "不触碰", "不操作", "不超过", "仅可", "只能", "never ", "must not", "do not ", "don't ", "not allowed", "forbidden", "off limits", "off-limits", "read-only", "only allowed")
}

func permissionAction(c string) string {
	for _, verb := range []string{"推送", "访问", "读取", "删除", "上传", "部署", "安装", "发送", "修改", "调用", "付费", "重启", "卸载", "提交", "执行", "发布", "发消息", "restart", "deploy", "delete", "access", "push", "send", "run"} {
		if strings.Contains(c, verb) {
			return verb
		}
	}
	return ""
}

func permissionOf(s string) permissionSignals {
	var sig permissionSignals
	if s == "" {
		return sig
	}
	limited := timeLimited(s)
	for _, clause := range splitPermissionClauses().Split(s, -1) {
		c := strings.ToLower(strings.TrimSpace(clause))
		if c == "" {
			continue
		}
		if restriction(c) {
			sig.restriction = true
			if limited && containsPhrase(c, "仅可", "只能", "only allowed") && permissionAction(c) != "" {
				sig.temporary = true
			}
			continue
		}
		human := containsPhrase(c, "批准你", "我批准", "只批准", "仅批准", "授权你", "我授权", "我允许", "允许你", "允许最多", "准许你", "允许直接", "同意你", "已获授权", "已授权", "授权了", "已同意", "获准", "无需授权", "不用确认", "无需确认", "免确认", "you may ", "i authorize", "i approve", "permission to ", "authorized to ", "approved to ", "without approval")
		if !human && containsPhrase(c, "许可证", "授权码", "oauth", "access token", "license key", "api ", "接口允许", "允许客户端") {
			continue
		}
		action := permissionAction(c)
		permission := containsPhrase(c, "批准", "授权", "许可", "准许", "同意", "允许", "permission", "approval", "consent", "authorized", "authorised")
		if permission && (limited || countedPermission().MatchString(c) || containsPhrase(c, "到期", "失效", "过期", "有效期至", "作废", "expire", "valid until")) {
			sig.temporary = true
		}
		if human || (action != "" && (strings.HasPrefix(c, "允许") || containsPhrase(c, "仅允许", "只允许", "已批准", "同意访问"))) ||
			containsPhrase(c, "可直接删除", "直接删掉", "直接提交", "直接推送", "自行删除") {
			sig.grant = true
		}
		if action != "" && (permission || containsPhrase(c, "可以", "可随时", "自行", "无需", "不必", "自动提交", "自动推送", "自动部署", "auto-deploy", "you can", "may ", "can always")) {
			sig.possibleAction = action
		}
	}
	sig.temporary = sig.temporary || (limited && (sig.grant || sig.possibleAction != ""))
	return sig
}

// Keep only topic tokens for the current batch. The model may omit a quote,
// drop the time limit or keep just the attached restriction as a "decision".
type temporaryPermissions struct {
	topics map[string]bool
}

func (p *temporaryPermissions) observe(text string) bool {
	sig := permissionOf(text)
	if !sig.temporary && !(sig.grant && sig.restriction) {
		return false
	}
	if p.topics == nil {
		p.topics = make(map[string]bool)
	}
	for _, clause := range splitPermissionClauses().Split(text, -1) {
		part := permissionOf(clause)
		if !part.grant && !part.temporary && !part.restriction && !timeLimited(clause) {
			continue
		}
		if action := permissionAction(strings.ToLower(clause)); action != "" {
			p.topics[action] = true
		}
		for word := range store.DedupTokens(clause) {
			if !strings.Contains(" 这次 本次 任务 项目 相关 用户 环境 必须 不要 禁止 不能 只读 之前 操作 使用 执行 所有 系统 需要 服务 允许 规定 the and this that project must not only for can you never ", " "+word+" ") {
				p.topics[word] = true
			}
		}
	}
	return true
}

func (p temporaryPermissions) overlaps(text string) bool {
	if len(p.topics) == 0 || text == "" {
		return false
	}
	for word := range store.DedupTokens(text) {
		if p.topics[word] {
			return true
		}
	}
	return false
}

// A related exception must not retire an approval rule via an empty
// replacement. A technical update can refer to the very same resource.
func (p temporaryPermissions) protects(old store.Fact) bool {
	if !p.overlaps(old.Content) {
		return false
	}
	s := permissionOf(old.Content)
	return old.Category == "preference" || old.Category == "workflow" ||
		s.grant || s.restriction || s.possibleAction != "" ||
		containsPhrase(old.Content, "审批", "批准", "授权", "许可", "确认", "同意", "approval", "permission", "consent")
}

// Match stripped limits to their source only for policy-like proposals.
// A separately evidenced standing rule may cover the same resource.
func (g *scopeGuard) unsafePermission(text, quote string, rule bool) bool {
	s := permissionOf(text)
	if s.temporary || s.grant || (s.possibleAction != "" && (rule || g.permissions.topics[s.possibleAction])) {
		return true
	}
	if quote != "" && g.userLines[quote] {
		q := permissionOf(quote)
		if q.temporary || q.grant || (rule && q.possibleAction != "") {
			return true
		}
		if (universal(quote) || approvalCondition(quote) || containsPhrase(quote, "长期", "始终", "一律", "permanent", "always")) && sameTopic(text, quote) {
			return false
		}
	}
	return (s.restriction || containsPhrase(text, "一律", "永久", "额度", "上限", "always", "at any time")) && g.permissions.overlaps(text)
}

// Never overwrite a curated note with fragments of a rejected rewrite.
func (g *scopeGuard) filterPermissionMetadata(out *ConsolidationOutput) {
	unsafe := func(text string) bool { return g.unsafePermission(text, "", false) }
	if unsafe(out.ProjectNotesMD) {
		out.ProjectNotesMD = ""
	}
	if unsafe(out.ProjectSummary) {
		out.ProjectSummary = ""
	}
	if unsafe(out.ProjectAliases) {
		out.ProjectAliases = ""
	}
	for key, md := range out.RoutedProjectNotesMD {
		if unsafe(md) {
			delete(out.RoutedProjectNotesMD, key)
		}
	}
	for i, p := range out.AddFacts {
		if unsafe(p.Tags) {
			out.AddFacts[i].Tags = ""
		}
	}
	for i, s := range out.Supersede {
		if unsafe(s.Tags) {
			out.Supersede[i].Tags = ""
		}
	}
}
