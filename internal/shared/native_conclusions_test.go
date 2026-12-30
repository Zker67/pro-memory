package shared

import (
	"os"
	"testing"
)

func TestNativeConclusionsRequireSameWorkspaceAndLiveSource(t *testing.T) {
	ctx := t.Context()
	s, other, st := fixture(t)
	in, path := adoptionPreview(t, s, "MEMORY.md", "global")
	lookup := func(c *Service, offset int) (FactPage, error) {
		return c.NativeConclusions(ctx, in.Grant, in.Ref, in.Version, 1, offset)
	}
	// Empty review storage is valid. Reading it must not create a proposal.
	if page := must(lookup(s, 0)); page.Total != 0 {
		t.Fatal(page)
	}
	projectFact := must(s.AdoptNative(ctx, in))
	in.Scope, in.Content = "global", "Keep confirmed notes concise"
	globalFact := must(s.AdoptNative(ctx, in))
	first, second := must(lookup(s, 0)), must(lookup(s, 1))
	if first.Total != 2 || first.NextOffset != 1 || second.NextOffset != 0 || len(first.Items) != 1 || len(second.Items) != 1 {
		t.Fatal(first, second)
	}
	rows := map[string]string{first.Items[0].ID: first.Items[0].Content, second.Items[0].ID: second.Items[0].Content}
	if rows[projectFact.ID] != projectFact.Content || rows[globalFact.ID] != globalFact.Content {
		t.Fatal(rows)
	}
	if page := must(lookup(other.WithNativeScope("all"), 0)); page.Total != 0 {
		t.Fatal("global source exposed another project's adoption")
	}
	if n := must(st.ForgetFact(projectFact.ID)); n != 1 {
		t.Fatalf("forgot %d facts", n)
	}
	if page := must(lookup(s, 0)); page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != globalFact.ID {
		t.Fatal("inactive adoption remained in counts or results", page)
	}
	check(t, os.WriteFile(path, []byte(adoptionSource+"!"), 0600))
	if page, err := lookup(s, 0); err == nil || page.Total != 0 {
		t.Fatal("accepted stale preview", page, err)
	}
	live := must(s.NativeRead(ctx, ReadInput{Grant: in.Grant, Ref: in.Ref}))
	in.Version = live.Version
	if page := must(lookup(s, 0)); page.Total != 0 {
		t.Fatal("reused stale citation for a changed source")
	}
	check(t, s.Revoke(ctx, in.Grant))
	if _, err := lookup(s, 0); err == nil {
		t.Fatal("accepted revoked source")
	}
	if page := must(s.Search(ctx, SearchInput{ID: globalFact.ID})); page.Total != 1 {
		t.Fatal("revocation should not modify the adopted fact")
	}
}
