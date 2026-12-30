package historymatch

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Only relax clearly worded questions. Do not strip operators from code,
// split file names or turn short, literal Chinese searches into fuzzy ones.
var questionPhrases = strings.NewReplacer(
	"查一下", " ", "帮我查一下", " ", "帮我查", " ", "帮我找一下", " ", "帮我找", " ", "请问", " ", "看一下", " ",
	"还记得", " ", "你还记得", " ", "回忆一下", " ", "找一下", " ", "搜索一下", " ", "搜一下", " ",
	"为什么要", " ", "为什么会", " ", "为什么", " ", "为何", " ", "如何解决", " ", "怎么解决", " ",
	"在哪儿", " ", "在哪里", " ", "哪次", " ", "哪一次", " ", "哪条消息", " ", "哪个会话", " ",
	"哪段对话", " ", "是怎么", " ", "是如何", " ", "有没有提到过", " ", "怎么回事", " ",
	"如何", " ", "怎么", " ", "是什么", " ", "什么", " ", "怎样", " ", "哪里", " ", "有没有", " ",
)

var questionFillers = strings.NewReplacer(
	"当时", " ", "以前", " ", "之前", " ", "上次", " ", "我们", " ", "那个", " ", "这个", " ",
)

func isASCIIWord(r rune) bool {
	return r < utf8.RuneSelf && (unicode.IsLetter(r) || unicode.IsDigit(r))
}

func questionEnding(s string) bool {
	return strings.HasSuffix(s, "？") || strings.HasSuffix(s, "吗") ||
		strings.HasSuffix(s, "?") && !strings.ContainsAny(s, "._:/\\-=&#")
}

func hanOnly(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return !unicode.Is(unicode.Han, r) })
}

func chineseQuestion(q string) (phrases []term, parts [][]term, question bool) {
	isHan := func(r rune) bool { return unicode.Is(unicode.Han, r) }
	if !strings.ContainsFunc(q, isHan) {
		return nil, nil, false
	}
	clean := questionPhrases.Replace(q)
	question = clean != q || questionEnding(q)
	// An isolated filename or URL may itself contain a question marker.
	if !strings.ContainsFunc(q, unicode.IsSpace) && strings.ContainsAny(q, "._:/\\-") &&
		(clean == q || !strings.ContainsFunc(clean, isHan)) {
		return nil, nil, false
	}
	if question {
		clean = strings.TrimSuffix(clean, "?")
	}
	clean = questionFillers.Replace(clean)
	// A filler alone must not turn "之前.txt" into ".txt" or silently
	// remove one keyword from a space-delimited AND query.
	if !question && (clean == q || strings.ContainsAny(q, "._:/\\-") || strings.ContainsFunc(q, unicode.IsSpace)) {
		return nil, nil, false
	}
	fields := strings.FieldsFunc(clean, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune("的了呢吗呀吧？。，、！；：", r)
	})
	if len(fields) > maxTerms {
		return nil, nil, false
	}
	meaningful := false
	for _, field := range fields {
		switch field {
		case "是", "做", "在", "要", "吗", "一下":
			continue
		case "和", "与", "以及", "跟", "把", "关于", "有关", "提到", "讲过", "讨论过", "说过", "聊过", "聊到":
			// Only remove isolated question scaffolding. Keep the same
			// words inside filenames, ordinary keyword lists and identifiers.
			if question {
				continue
			}
		}
		// Boundaries in a question such as "如何读取app.json文件" are
		// useful even without spaces. Leave punctuation within names intact.
		var prev rune
		begin := 0
		for i, r := range field {
			if (isASCIIWord(prev) && unicode.Is(unicode.Han, r)) || (unicode.Is(unicode.Han, prev) && isASCIIWord(r)) {
				phrases = append(phrases, compile(field[begin:i]))
				begin = i
			}
			prev = r
		}
		phrases = append(phrases, compile(field[begin:]))
		if len(phrases) > maxTerms {
			return nil, nil, false
		}
		meaningful = meaningful || utf8.RuneCountInString(field) >= 2 && strings.ContainsFunc(field, func(r rune) bool {
			return unicode.IsLetter(r) || unicode.IsDigit(r)
		})
	}
	if !meaningful {
		return nil, nil, false
	}
	return phrases, splitPhrases(phrases), question
}

// Try two- and three-character chunks across short Han compounds. Cover
// every character, without a dictionary or guessing the position of a
// three-character word. Cap the combinations and never keep a partial one.
func splitPhrases(phrases []term) [][]term {
	const maxVariants = 16
	var out [][]term
	var path [maxTerms]term
	var visit func(i, n int, rest []rune)
	visit = func(i, n int, rest []rune) {
		if len(out) == maxVariants {
			return
		}
		if len(rest) == 0 && i == len(phrases) {
			if n > len(phrases) {
				out = append(out, slices.Clone(path[:n]))
			}
			return
		}
		if n == len(path) {
			return
		}
		if len(rest) == 0 {
			p := phrases[i]
			i++
			rest = []rune(p.value)
			if len(rest) < 4 || len(rest) > 12 || !hanOnly(p.value) {
				path[n] = p
				visit(i, n+1, nil)
				return
			}
		}
		// Prefer a leading three-rune noun for odd lengths (数据库 + 迁移).
		// Other complete splits remain eligible for matching.
		widths := [2]int{2, 3}
		if len(rest)%2 != 0 {
			widths = [2]int{3, 2}
		}
		for _, width := range widths {
			if len(rest) >= width && len(rest)-width != 1 {
				path[n] = term{value: string(rest[:width])}
				visit(i, n+1, rest[width:])
			}
		}
	}
	visit(0, 0, nil)
	return out
}
