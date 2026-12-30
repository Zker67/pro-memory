package llm

import (
	"strings"
	"unicode/utf8"

	"github.com/Zker67/pro-memory/internal/collector"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

// EligibleSharedPreference expects a direct user message from an authorized
// history record. The caller verifies provenance and the current grant. Only
// an unambiguous personal communication preference can cross project bounds.
func EligibleSharedPreference(st *store.Store, projectKey, content, evidence string) bool {
	content, evidence = strings.TrimSpace(content), strings.TrimSpace(evidence)
	projectKey = strings.TrimSpace(projectKey)
	if st == nil || projectKey == "" || projectKey == store.ScopeGlobal || content == "" || evidence == "" ||
		utf8.RuneCountInString(content) > store.MaxFactRunes || utf8.RuneCountInString(evidence) > store.MaxFactRunes {
		return false
	}
	if containsPhrase(evidence, "用户希望", "用户偏好") ||
		containsPhrase(content, "始终", "一律", "always ") && !containsPhrase(evidence, "始终", "一律", "always ") {
		return false
	}
	// A shared word is not corroboration. Match the complete meaning we
	// recognize, including requested language and any additional condition.
	want := communicationRule(content)
	if want == "" || want != communicationRule(evidence) {
		return false
	}
	p := project.Identity{Key: projectKey}
	g := newScopeGuard(&Consolidator{store: st}, p,
		[]collector.Message{{Role: "user", Text: evidence, Project: p}}, routingPlan{})
	f := FactProposal{Scope: store.ScopeGlobal, Category: "preference", Content: content, UserQuote: evidence}
	return g.classify(&f) && f.Scope == store.ScopeGlobal && f.Content == evidence
}

// SameSharedPreferenceTopic compares two complete, understood preferences.
// Changing a language is valid. Replacing an approval rule with a language
// preference, or guessing the meaning of an unfamiliar old entry, is not.
func SameSharedPreferenceTopic(old, replacement string) bool {
	a, _, _ := strings.Cut(communicationRule(old), ":")
	b, _, _ := strings.Cut(communicationRule(replacement), ":")
	return a != "" && a == b
}

// Strip only affirmative, non-conditional framing. Unsupported clauses,
// quoted instructions and negations must not become a positive rule.
func communicationRule(text string) string {
	if limitedContext(text) || timeLimited(text) || oneOffSchedule(text) ||
		strings.ContainsAny(text, "\r\n:：/\\@[]<>“”「」\"?？") {
		return ""
	}
	s := strings.ToLower(strings.TrimSpace(strings.TrimRight(strings.TrimSpace(text), "。.!！")))
	for {
		before := s
		for _, prefix := range []string{
			"我希望", "我喜欢", "我偏好", "用户偏好", "用户希望", "请", "所有项目", "每个项目", "各个项目", "全部项目", "跨项目", "任何项目",
			"所有会话", "所有回复", "全局", "以后都", "以后", "一律", "始终", "默认", "都", "优先", "改为", "改用", "改成", "统一",
			"i prefer ", "i want you to ", "please ", "in all projects", "for all projects", "across projects", "always ", "by default",
		} {
			if rest, ok := strings.CutPrefix(s, prefix); ok {
				s = strings.TrimLeft(rest, " ，,")
				break
			}
		}
		if s == before {
			break
		}
	}
	switch s {
	case "先说结论", "先给结论", "先给出结论", "结论先行", "回复先说结论", "回答先说结论", "先说结论再回答", "lead with the conclusion":
		return "order:conclusion first"
	case "先解释再给结论", "先给细节再说结论", "结论放最后", "end with the conclusion":
		return "order:conclusion last"
	case "简洁回复", "简短回复", "回复简洁", "回复简短", "简洁回答", "简短回答", "回答简洁", "回答简短", "keep replies concise", "reply concisely":
		return "length:concise"
	case "详细回复", "回复详细", "详细回答", "回答详细", "reply in detail":
		return "length:detailed"
	}
	for _, lang := range []string{"中文", "简体中文", "繁体中文", "英语", "英文", "日语"} {
		for _, verb := range []string{"回复", "答复", "回答", "沟通", "回复我", "回答我", "跟我沟通", "与我沟通"} {
			for _, prep := range []string{"用", "使用", ""} {
				if s == prep+lang+verb || s == verb+prep+lang || s == verb+"默认"+prep+lang || s == prep+lang {
					if lang == "英语" {
						return "language:英文"
					}
					return "language:" + lang
				}
			}
		}
	}
	for _, lang := range []string{"english", "chinese", "simplified chinese", "traditional chinese", "japanese"} {
		if s == "reply in "+lang || s == "respond in "+lang || s == "answer in "+lang {
			return "language:" + lang
		}
	}
	return ""
}
