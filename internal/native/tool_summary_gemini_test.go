package native

import (
	"fmt"
	"strings"
	"testing"
)

func TestGeminiToolJournalVisibility(t *testing.T) {
	const src = `{"sessionId":"one","cwd":"workspace"}
{"id":"1","type":"gemini","toolCalls":[{"id":"old","name":"read_file","status":"success"}]}
{"$patch":{"updates":[{"id":"1","toolCalls":[{"id":"kept","name":"run_shell_command","status":"error","args":"SECRET"}]}]}}
{"id":"2","type":"gemini","toolCalls":[{"id":"gone","name":"read_file","status":"success"}]}
{"$rewindTo":"2"}
{"id":"3","type":"gemini","toolCalls":[{"id":"gone2","name":"write_file"}]}
{"$patch":{"removeIds":["3"]}}
`
	for _, sample := range []struct{ ext, data string }{
		{"jsonl", src},
		{"json", `{"sessionId":"one","cwd":"workspace","messages":[{"id":"a","type":"gemini","toolCalls":[{"id":"kept","name":"run_shell_command","status":"error","args":"SECRET"}]}]}`},
	} {
		read := func(project string) (ToolSummary, error) {
			return SummarizeTools(t.Context(), "gemini", "one", project, []ToolInput{{Root: t.TempDir(), RelativePath: "session-x." + sample.ext, ReadSeeker: strings.NewReader(sample.data)}})
		}
		r, err := read("workspace")
		if err != nil || r.Calls != 1 || len(r.Groups) != 1 || r.Groups[0].Label != commandGroup || r.Groups[0].Failed != 1 || strings.Contains(fmt.Sprint(r), "SECRET") {
			t.Fatal(r, err)
		}
		if _, err := read("elsewhere"); err == nil {
			t.Fatal("wrong workspace")
		}
	}
}
