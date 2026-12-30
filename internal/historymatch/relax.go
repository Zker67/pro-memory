package historymatch

import (
	"strings"
	"unicode/utf8"
)

// A second pass may elide conversational wrappers. It must keep at least
// two searchable concepts, never split an identifier, and never equate
// "do not use X for Y" with an affirmative statement about X and Y.
func (m *Matcher) relaxQuestion() *Matcher {
	if !m.question {
		return nil
	}
	out := &Matcher{literal: m.literal, question: true}
	changed := false
	for _, field := range m.phrases {
		s := field.value
		if !hanOnly(s) {
			out.phrases = append(out.phrases, field)
			continue
		}
		switch s {
		case "放在一起", "一起讨论", "一起提到", "同时提到", "同时出现", "一起用":
			changed = true
			continue
		}
		for _, prefix := range []string{"提到过", "讨论过", "聊过", "说过", "具体", "关于", "有关", "处理", "解决"} {
			s = strings.TrimPrefix(s, prefix)
		}
		for _, cue := range negativeUse {
			if strings.HasPrefix(s, cue) {
				out.negative = cue
				s = strings.TrimPrefix(s, cue)
				break
			}
		}
		for _, suffix := range []string{"处理方案", "解决方案", "问题", "方案", "步骤", "方法", "原因", "讨论", "对话", "聊天记录"} {
			s = strings.TrimSuffix(s, suffix)
		}
		if s != "" && utf8.RuneCountInString(s) == 1 && s != field.value {
			return nil
		}
		changed = changed || s != field.value
		if s != "" {
			out.phrases = append(out.phrases, compile(s))
		}
	}
	if !changed || len(out.phrases) == 0 {
		return nil
	}
	out.parts = splitPhrases(out.phrases)
	useful := 0
	for _, word := range out.concepts() {
		if utf8.RuneCountInString(word) >= 2 {
			useful++
		}
	}
	if useful < 2 {
		return nil
	}
	return out
}

var negativeUse = []string{
	"不再使用", "不再采用", "不要使用", "不需要用", "没有使用", "没有采用",
	"不使用", "不采用", "不依赖", "不参与", "不负责", "不用于", "不通过", "不需要",
	"未使用", "未采用", "不用", "无需", "禁用", "停用",
}

func (m *Matcher) accepts(text string, w window) bool {
	if m.negative == "" {
		return true
	}
	if strings.ContainsAny(text[w.start:w.end], "。！？；;!?\n\r") {
		return false
	}
	// Check the clause immediately before either edge of the hit. This
	// allows both "不用 X 做 Y" and "X 不参与 Y", but not "不用 Z。X 做 Y".
	for _, end := range []int{w.start, w.end} {
		start := end
		for i := 0; i < 12 && start > 0; i++ {
			r, n := utf8.DecodeLastRuneInString(text[:start])
			if strings.ContainsRune("，。！？；、,;!?\n\r但却", r) {
				break
			}
			start -= n
		}
		clause := text[start:end]
		for _, cue := range negativeUse {
			if i := strings.LastIndex(clause, cue); i >= 0 {
				before := clause[:i]
				if !strings.HasSuffix(before, "非") && !strings.HasSuffix(before, "不是") && !strings.HasSuffix(before, "不能") {
					return true
				}
			}
		}
	}
	return false
}
