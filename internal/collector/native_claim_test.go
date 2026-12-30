package collector

import (
	"slices"
	"testing"

	"github.com/Zker67/pro-memory/internal/nativeclaim"
)

func TestNativeClaimSourcesSurviveNormalization(t *testing.T) {
	makeTurn := func(id int64, role string, files ...string) Message {
		return Message{Source: "native", AgentID: "alma", OriginRoot: "original", SessionKey: "one", CursorID: id, Role: role,
			NativeRows: []nativeclaim.Row{{ID: id, Revision: 3}}, Text: "Preserve this exact instruction across all releases.", ModifiedFiles: files}
	}
	a, b := makeTurn(7, "user"), makeTurn(3, "user")
	c, d, e := makeTurn(8, "assistant", "private.go"), makeTurn(9, "assistant"), makeTurn(10, "assistant", "public.go")
	got := NormalizeMessages([]Message{a, b, c, d, e}, true)
	if len(got) != 2 || got[0].CursorID != 7 || got[1].CursorID != 10 {
		t.Fatal("display cursor changed", got)
	}
	if !slices.Equal(got[0].NativeRows, []nativeclaim.Row{a.NativeRows[0], b.NativeRows[0]}) {
		t.Fatal("lost merged source", got[0].NativeRows)
	}
	if !slices.Equal(got[1].NativeRows, []nativeclaim.Row{c.NativeRows[0], e.NativeRows[0]}) || !slices.Contains(got[1].ModifiedFiles, "private.go") {
		t.Fatal("carried file lost its origin", got[1])
	}
	if len(a.NativeRows) != 1 || len(c.NativeRows) != 1 {
		t.Fatal("normalization mutated source messages")
	}
}
