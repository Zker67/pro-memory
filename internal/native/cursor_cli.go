package native

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

// Cursor's directory slug is lossy. Only an exact, unique encoding of a
// registered local root is eligible. Never walk drives to guess paths or
// fetch the IDE's separately authorized database for CLI metadata.
func cursorRegisteredProjects(st *store.Store) (map[string]string, error) {
	projects, err := st.ListProjectRecords("", "")
	if err != nil {
		return nil, err
	}
	return cursorProjectIndex(projects), nil
}

func cursorProjectIndex(projects []store.ProjectRecord) map[string]string {
	bySlug := make(map[string]string, len(projects))
	for _, p := range projects {
		if !filepath.IsAbs(p.Root) || strings.HasPrefix(filepath.ToSlash(p.Root), "//") {
			continue
		}
		slug := cursorProjectSlug(p.Root)
		if slug == "" {
			continue
		}
		root := p.Root
		if p.Status != project.StatusActive || (p.Role != project.RoleProject && p.Role != project.RoleHub) {
			root = ""
		}
		if prev, ok := bySlug[slug]; ok && prev != root {
			root = ""
		}
		bySlug[slug] = root
	}
	return bySlug
}

var cursorSlugEncoding = strings.NewReplacer(":/", "-", "/", "-", " ", "-", "_", "-")

func cursorProjectSlug(path string) string {
	path = strings.TrimLeft(filepath.ToSlash(canonical(path)), "/")
	return cursorSlugEncoding.Replace(path)
}

func cursorProjectFor(index map[string]string, path string) string {
	for dir := filepath.Dir(path); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if strings.EqualFold(filepath.Base(dir), "agent-transcripts") {
			return index[canonical(filepath.Base(filepath.Dir(dir)))]
		}
	}
	return ""
}

var cursorZone = regexp.MustCompile(`^(.+) \(UTC(?:([+-])([0-9]{1,2})(?::([0-9]{2}))?)?\)$`)

// A wrapped clock belongs to Cursor only when outside the user's query.
// A timestamp-only row marks e.g. an image turn and is not itself a prompt.
func cursorTurnTime(text string) (int64, bool) {
	prefix, _, hasQuery := strings.Cut(text, "<user_query>")
	before, tail, found := strings.Cut(prefix, "<timestamp>")
	if !found {
		return 0, false
	}
	date, after, closed := strings.Cut(tail, "</timestamp>")
	marker := !hasQuery && strings.TrimSpace(before) == "" && strings.TrimSpace(after) == ""
	if !closed || !hasQuery && !marker || len(date) > 96 || strings.Contains(after, "<timestamp>") {
		return 0, false
	}
	fields := cursorZone.FindStringSubmatch(strings.TrimSpace(date))
	if fields == nil {
		return 0, false
	}
	value, sign := fields[1], 1
	if fields[2] == "-" {
		sign = -1
	}
	hours, _ := strconv.Atoi(fields[3])
	minutes, _ := strconv.Atoi(fields[4])
	if hours > 14 || minutes >= 60 || hours == 14 && minutes != 0 {
		return 0, false
	}
	clock, err := time.Parse("Monday, Jan 2, 2006, 3:04 PM", value)
	if err != nil || !strings.HasPrefix(value, clock.Weekday().String()+",") {
		return 0, false
	}
	return clock.Unix() - int64(sign*(hours*3600+minutes*60)), marker
}
