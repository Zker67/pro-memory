package store

import "testing"

func TestHistoryPromptBeforeReaderWindow(t *testing.T) {
	ctx := t.Context()
	st := historyFixture(t)
	roots := map[string]string{"codex": "granted"}
	// All rows share the same clock tick. The preceding question must use
	// the reader's (time, ID) order and the same grant and project filters.
	rows := []NativeMessage{
		{UID: "prior", Role: "user", Body: "first question"},
		{UID: "mine", Role: "user", Body: "current question", Owner: "s"},
		{UID: "copy", Role: "user", Body: "inherited", Owner: "parent"},
		{UID: "task", Role: "user", Body: "delegated", Subagent: true},
		{UID: "elsewhere", Role: "user", Body: "other project", CWD: "/elsewhere"},
		{UID: "revoked", Role: "user", Body: "other root", Root: "revoked"},
		{UID: "answer", Role: "assistant", Body: "continued answer"},
		{UID: "next", Role: "user", Body: "next question"},
	}
	for i := range rows {
		r := &rows[i]
		r.Host, r.Session, r.Status, r.TS = "codex", "s", "history", 100
		if r.Root == "" {
			r.Root = roots["codex"]
		}
		if r.CWD == "" {
			r.CWD = "/work"
		}
	}
	if _, _, err := st.CommitNative(ctx, NativeFile{Key: "file", Stamp: "done"}, rows); err != nil {
		t.Fatal(err)
	}
	page, err := st.History(ctx, roots, HistoryFilter{Project: "/work"})
	if err != nil || len(page.Threads) != 1 {
		t.Fatalf("missing test session: %+v, %v", page, err)
	}
	thread := page.Threads[0]
	full, err := st.Transcript(ctx, roots, thread, "", 0, 4, 1)
	if err != nil || len(full.Messages) != 1 || full.Messages[0].Body != "continued answer" || full.PreviousPrompt == 0 {
		t.Fatalf("answer page lacks question anchor: %+v, %v", full, err)
	}
	prompts, err := st.PromptTranscript(ctx, roots, thread, "", full.PreviousPrompt, 0, 1)
	if err != nil || prompts.Total != 3 || prompts.Offset != 1 || len(prompts.Messages) != 1 || prompts.Messages[0].Body != "current question" {
		t.Fatalf("wrong question selected: %+v, %v", prompts, err)
	}
	window, err := st.TranscriptWindow(ctx, roots, thread, full.Messages[0].ID, 0, 1, 0)
	if err != nil || len(window.Messages) != 1 || window.PreviousPrompt != 0 {
		t.Fatalf("context reader unexpectedly followed an off-page prompt: %+v, %v", window, err)
	}
}
