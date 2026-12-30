package shared

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNativeListAnchorOnlyInVisibleResults(t *testing.T) {
	s, _, _ := fixture(t)
	s, source, path := sampleLibrary(t, s)
	ctx := t.Context()
	other := filepath.Join(filepath.Dir(path), "USER.md")
	check(t, os.WriteFile(other, []byte("Other topic"), 0600))
	for _, grant := range []string{source.Grant, ""} {
		in := NativeInput{Grant: grant, Agent: "hermes", Sort: "title", Kind: "memory", Limit: 2}
		rows := must(s.NativeList(ctx, in))
		if rows.Total != 2 || len(rows.Items) != 2 || rows.Items[1].Title != "USER.md" {
			t.Fatal(rows)
		}
		in.AnchorRef = rows.Items[1].Ref
		in.Limit = 1
		got := must(s.NativeList(ctx, in))
		if got.StartOffset != 1 || got.NextOffset != 0 || got.Revision != rows.Revision || len(got.Items) != 1 || got.Items[0].Ref != in.AnchorRef {
			t.Fatal("anchor did not land on the correct page", got)
		}
		in.Query = "amber"
		if _, err := s.NativeList(ctx, in); err == nil {
			t.Fatal("jump bypassed a keyword filter")
		}
		in.Query = ""
		in.Kind = "summary"
		if _, err := s.NativeList(ctx, in); err == nil {
			t.Fatal("jump bypassed a kind filter")
		}
	}
}
