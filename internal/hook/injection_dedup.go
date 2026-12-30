package hook

import "strings"

// Preserve case, values, negations, and technical punctuation while comparing
// inline Markdown code spans with the plain prose used by the recall engine.
func comparableBullet(s string) string {
	s = strings.TrimSuffix(strings.TrimSpace(s), "。")
	if strings.Count(s, "`")%2 != 0 {
		return s
	}
	return strings.ReplaceAll(s, "`", "")
}
