package native

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestCursorTurnTime(t *testing.T) {
	const stamp = "Thursday, Jul 23, 2026, 4:00 PM"
	for _, tc := range []struct {
		zone   string
		offset int
	}{
		{"+8", 8 * 3600}, {"-03:30", -(3*3600 + 1800)}, {"", 0}, {"+05:45", 5*3600 + 2700},
	} {
		marker := "<timestamp>\n" + stamp + " (UTC" + tc.zone + ")\n</timestamp>"
		expected := time.Date(2026, 7, 23, 16, 0, 0, 0, time.FixedZone("local", tc.offset)).Unix()
		if got, hidden := cursorTurnTime(marker); got != expected || !hidden {
			t.Fatalf("marker %s: %d %v", tc.zone, got, hidden)
		}
		if got, hidden := cursorTurnTime(marker + "<user_query>hi</user_query>"); got != expected || hidden {
			t.Fatalf("prompt %s: %d %v", tc.zone, got, hidden)
		}
	}
	for _, invalid := range []string{"UTC+15", "UTC+14:01", "UTC-04:72", "UTC+28", "UTC+a", "UTC+3:-2", "UTC+3:0", "CET"} {
		if ts, _ := cursorTurnTime("<timestamp>" + stamp + " (" + invalid + ")</timestamp>"); ts != 0 {
			t.Fatalf("accepted malformed zone %s", invalid)
		}
	}
	for _, text := range []string{
		"<user_query><timestamp>" + stamp + " (UTC+8)</timestamp></user_query>",
		"Here is a timestamp: <timestamp>" + stamp + " (UTC+8)</timestamp>",
		"<timestamp>Friday, Jul 23, 2026, 4:00 PM (UTC+8)</timestamp>",
	} {
		if ts, hidden := cursorTurnTime(text); ts != 0 || hidden {
			t.Fatal("interpreted query text as metadata")
		}
	}
}

func TestCursorTurnAcrossAppend(t *testing.T) {
	root := t.TempDir()
	name := "agent-transcripts/session/session.jsonl"
	const prompt = `{"role":"user","message":{"content":[{"type":"text","text":"<timestamp>Thursday, Jul 23, 2026, 4:00 PM (UTC+8)</timestamp><user_query>important request</user_query>"}]}}
`
	path := extraFixture(t, root, name, prompt)
	first, start, err := readExtraFixture(t, "cursor", root, path, Cursor{})
	if err != nil || len(first) != 1 || first[0].Text != "important request" || first[0].Timestamp == 0 || strings.Contains(start.State, "important") {
		t.Fatalf("first: %+v %v", first, err)
	}
	tail := `{"role":"assistant","message":{"content":[{"type":"text","text":"reply"}]}}
{"type":"turn_ended","status":"completed"}
{"role":"assistant","message":{"content":[{"type":"text","text":"unrelated"}]}}
{"role":"user","message":{"content":[{"type":"text","text":"<timestamp>Thursday, Jul 23, 2026, 4:04 PM (UTC+8)</timestamp>"}]}}
{"role":"assistant","message":{"content":[{"type":"text","text":"image reply"}]}}
{"role":"user","message":{"content":[{"type":"text","text":"undated"}]}}
{"role":"assistant","message":{"content":[{"type":"text","text":"undated reply"}]}}
`
	extraFixture(t, root, name, prompt+tail)
	more, _, err := readExtraFixture(t, "cursor", root, path, start)
	if err != nil || len(more) != 5 || more[0].Timestamp != first[0].Timestamp || more[1].Timestamp != 0 || more[2].Timestamp != first[0].Timestamp+240 || more[3].Timestamp != 0 || more[4].Timestamp != 0 {
		t.Fatalf("resumed: %+v %v", more, err)
	}
}

func TestCursorProjectIdentity(t *testing.T) {
	base := t.TempDir()
	rec := store.ProjectRecord{Role: project.RoleProject, Status: project.StatusActive, Root: filepath.Join(base, "the project")}
	slug := cursorProjectSlug(rec.Root)
	log := filepath.Join(base, slug, "agent-transcripts", "id", "subagents", "child.jsonl")
	if got := cursorProjectFor(cursorProjectIndex([]store.ProjectRecord{rec}), log); got != rec.Root {
		t.Fatalf("unique: %q", got)
	}
	for _, name := range []string{"the-project", "the_project", "the/project"} {
		other := rec
		other.Root = filepath.Join(base, name)
		if got := cursorProjectFor(cursorProjectIndex([]store.ProjectRecord{rec, other}), log); got != "" {
			t.Fatalf("resolved ambiguous project %q", got)
		}
	}
	if got := cursorProjectFor(cursorProjectIndex([]store.ProjectRecord{rec}), filepath.Join(base, slug+"-subdir", "agent-transcripts", "id.jsonl")); got != "" {
		t.Fatal("partial slug matched")
	}
	for _, unavailable := range []store.ProjectRecord{
		{Root: rec.Root, Role: project.RoleProject, Status: project.StatusArchived},
		{Root: rec.Root, Role: project.RoleReference, Status: project.StatusActive},
	} {
		if got := cursorProjectFor(cursorProjectIndex([]store.ProjectRecord{unavailable}), log); got != "" {
			t.Fatal("used an ineligible project's path")
		}
	}
}
