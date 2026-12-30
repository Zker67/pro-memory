package nativememory

import (
	"strings"
	"testing"
)

func TestMatchCacheVersionAndQuery(t *testing.T) {
	doc := Item{Ref: "nm1_sharing"}
	prefix := strings.Repeat("甲", 270)
	before := prefix + "旧词 /home/test/credential"
	after := prefix + "新词 /home/test/credential"
	for _, tc := range []struct {
		body, q string
		found   bool
	}{
		{before, "旧词", true}, {before, "旧词", true}, {after, "旧词", false}, {after, "新词", true}, {after, "credential", false}, {before, "新词", false},
	} {
		got, offset, found := cachedMatch(doc, tc.body, tc.q)
		if found != tc.found || strings.Contains(got, "credential") || found && (offset < 1 || !strings.Contains(got, tc.q)) {
			t.Fatal("unsafe or stale result")
		}
	}
}
