package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/redact"
)

// ProjectRecord represents an entry in the persistent project registry.
type ProjectRecord struct {
	Key         string `json:"project_key"`
	Name        string `json:"name"`
	Root        string `json:"root"`
	Role        string `json:"role"` // project | hub | reference
	Aliases     string `json:"aliases"`
	Summary     string `json:"summary"`
	ParentKey   string `json:"parent_key"`
	Status      string `json:"status"` // active | archived
	Realm       string `json:"realm,omitempty"`
	UpdatedAt   int64  `json:"updated_at"`
	ActiveFacts int64  `json:"active_facts,omitempty"`
}

func (p ProjectRecord) Identity() project.Identity {
	return project.Identity{
		Key:  p.Key,
		Name: p.Name,
		Root: p.Root,
	}
}

// NormalizeRealm lowercases a realm slug and drops characters outside [a-z0-9_-].
func NormalizeRealm(realm string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(realm)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// AllowsCrossProjectRealm is the single rule for realm boundaries between a source and target project:
// only identical realms (including both empty) may read or write across projects; everything else fails closed.
func AllowsCrossProjectRealm(srcRealm, dstRealm string) bool {
	return NormalizeRealm(srcRealm) == NormalizeRealm(dstRealm)
}

// parentRealm returns the realm of parentKey, or "" when it is unknown.
func (s *Store) parentRealm(parentKey string) string {
	if parentKey == "" {
		return ""
	}
	var realm string
	_ = s.db.QueryRow(`SELECT realm FROM projects WHERE project_key = ?`, parentKey).Scan(&realm)
	return realm
}

func (s *Store) upsertProjectIdentity(id project.Identity) error {
	if id.Key == "" || id.Key == ScopeGlobal {
		return nil
	}
	now := time.Now().Unix()
	var existing ProjectRecord
	err := s.db.QueryRow(`
		SELECT project_key, name, root, role, aliases, summary, parent_key, status, realm, updated_at
		FROM projects WHERE project_key = ?
	`, id.Key).Scan(
		&existing.Key, &existing.Name, &existing.Root, &existing.Role,
		&existing.Aliases, &existing.Summary, &existing.ParentKey, &existing.Status, &existing.Realm, &existing.UpdatedAt,
	)

	if errors.Is(err, sql.ErrNoRows) {
		hints := project.Inspect(id.Root)
		parentKey := s.findEnclosingHubKey(id.Root, id.Key)
		_, insErr := s.db.Exec(`
			INSERT INTO projects(project_key, name, root, role, aliases, summary, parent_key, status, realm, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, id.Key, id.Name, id.Root, project.RoleProject, project.NormalizeAliases(hints.Aliases...), hints.Summary, parentKey, project.StatusActive, s.parentRealm(parentKey), now)
		return insErr
	}
	if err != nil {
		return err
	}

	summary := existing.Summary
	aliases := existing.Aliases
	parentKey := existing.ParentKey
	if strings.TrimSpace(summary) == "" && id.Root != "" {
		hints := project.Inspect(id.Root)
		if hints.Summary != "" {
			summary = hints.Summary
		}
		if len(hints.Aliases) > 0 {
			aliases = project.NormalizeAliases(aliases, strings.Join(hints.Aliases, ","))
		}
	}
	if parentKey == "" && existing.Role != project.RoleHub && id.Root != "" {
		parentKey = s.findEnclosingHubKey(id.Root, id.Key)
	}
	realm := existing.Realm
	if realm == "" {
		realm = s.parentRealm(parentKey)
	}

	_, err = s.db.Exec(`
		UPDATE projects
		SET name = ?, root = ?, aliases = ?, summary = ?, parent_key = ?, realm = ?, updated_at = ?
		WHERE project_key = ?
	`, id.Name, id.Root, aliases, summary, parentKey, realm, now, id.Key)
	return err
}

// UpsertProjectRecord inserts or updates a full ProjectRecord (used by CLI `projects set/scan` and tests).
func (s *Store) UpsertProjectRecord(rec ProjectRecord) (ProjectRecord, error) {
	if rec.Key == "" || rec.Key == ScopeGlobal {
		return ProjectRecord{}, errors.New("valid project_key is required")
	}
	rec.Role = project.NormalizeRole(rec.Role)
	rec.Status = project.NormalizeStatus(rec.Status)
	rec.Aliases = project.NormalizeAliases(rec.Aliases)
	rec.Summary = strings.TrimSpace(redact.Sanitize(rec.Summary))
	if rec.ParentKey == rec.Key {
		rec.ParentKey = ""
	}
	if rec.ParentKey == "" && rec.Role != project.RoleHub && rec.Root != "" {
		rec.ParentKey = s.findEnclosingHubKey(rec.Root, rec.Key)
	}
	rec.Realm = NormalizeRealm(rec.Realm)
	if rec.Realm == "" {
		rec.Realm = s.parentRealm(rec.ParentKey)
	}
	rec.UpdatedAt = time.Now().Unix()
	var prevRealm string
	_ = s.db.QueryRow(`SELECT realm FROM projects WHERE project_key = ?`, rec.Key).Scan(&prevRealm)

	_, err := s.db.Exec(`
		INSERT INTO projects(project_key, name, root, role, aliases, summary, parent_key, status, realm, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(project_key) DO UPDATE SET
			name = excluded.name,
			root = excluded.root,
			role = excluded.role,
			aliases = excluded.aliases,
			summary = excluded.summary,
			parent_key = excluded.parent_key,
			status = excluded.status,
			realm = excluded.realm,
			updated_at = excluded.updated_at
	`, rec.Key, rec.Name, rec.Root, rec.Role, rec.Aliases, rec.Summary, rec.ParentKey, rec.Status, rec.Realm, rec.UpdatedAt)
	if err != nil {
		return ProjectRecord{}, err
	}
	// If this record just became a hub, backfill parent_key for any existing registered child projects lacking one.
	if rec.Role == project.RoleHub && rec.Root != "" {
		s.backfillHubChildren(rec.Key, rec.Root)
	}
	// A hub's realm flows down to children that have not chosen their own realm yet; when the hub is
	// re-realmed, children still on its previous realm (i.e. inherited it) move along.
	if rec.Role == project.RoleHub {
		if rec.Realm != "" {
			_, _ = s.db.Exec(`UPDATE projects SET realm = ? WHERE parent_key = ? AND realm = ''`, rec.Realm, rec.Key)
		}
		if prevRealm != "" && prevRealm != rec.Realm {
			_, _ = s.db.Exec(`UPDATE projects SET realm = ? WHERE parent_key = ? AND realm = ?`, rec.Realm, rec.Key, prevRealm)
		}
	}
	return s.GetProjectByKey(rec.Key)
}

// UpdateProjectProfile updates a project's summary and/or merges aliases without touching role or status.
func (s *Store) UpdateProjectProfile(projectKey, summary, extraAliases string) error {
	projectKey = strings.TrimSpace(projectKey)
	if projectKey == "" || projectKey == ScopeGlobal {
		return nil
	}
	summary = strings.TrimSpace(redact.Sanitize(summary))
	extraAliases = strings.TrimSpace(redact.Sanitize(extraAliases))
	if summary == "" && extraAliases == "" {
		return nil
	}
	rec, err := s.GetProjectByKey(projectKey)
	if err != nil {
		return err
	}
	if summary != "" {
		rec.Summary = summary
	}
	if extraAliases != "" {
		rec.Aliases = project.NormalizeAliases(rec.Aliases, extraAliases)
	}
	now := time.Now().Unix()
	_, err = s.db.Exec(`UPDATE projects SET summary = ?, aliases = ?, updated_at = ? WHERE project_key = ?`, rec.Summary, rec.Aliases, now, projectKey)
	return err
}

func (s *Store) GetProjectByKey(projectKey string) (ProjectRecord, error) {
	var rec ProjectRecord
	err := s.db.QueryRow(`
		SELECT p.project_key, p.name, p.root, p.role, p.aliases, p.summary, p.parent_key, p.status, p.realm, p.updated_at,
		       (SELECT COUNT(*) FROM facts f WHERE f.scope = 'project' AND f.project_key = p.project_key AND f.status = 'active')
		FROM projects p
		WHERE p.project_key = ?
	`, projectKey).Scan(
		&rec.Key, &rec.Name, &rec.Root, &rec.Role, &rec.Aliases,
		&rec.Summary, &rec.ParentKey, &rec.Status, &rec.Realm, &rec.UpdatedAt, &rec.ActiveFacts,
	)
	return rec, err
}

// ResolveRegisteredProject looks up a project by exact key, key prefix, directory path, name, or alias.
func (s *Store) ResolveRegisteredProject(target string) (ProjectRecord, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return ProjectRecord{}, errors.New("project target cannot be empty")
	}
	if rec, err := s.GetProjectByKey(target); err == nil {
		return rec, nil
	}
	// Try resolving as a filesystem path.
	resolved := project.Resolve(target)
	if resolved.Key != "" && resolved.Key != ScopeGlobal {
		if rec, err := s.GetProjectByKey(resolved.Key); err == nil {
			return rec, nil
		}
	}
	all, err := s.ListProjectRecords("", "")
	if err != nil {
		return ProjectRecord{}, err
	}
	lower := strings.ToLower(target)
	for _, rec := range all {
		if strings.HasPrefix(strings.ToLower(rec.Key), lower) || strings.EqualFold(rec.Name, target) {
			return rec, nil
		}
		for _, a := range strings.Split(rec.Aliases, ",") {
			if strings.EqualFold(strings.TrimSpace(a), target) {
				return rec, nil
			}
		}
	}
	return ProjectRecord{}, fmt.Errorf("project %q not found in registry", target)
}

func (s *Store) ListProjectRecords(roleFilter, statusFilter string) ([]ProjectRecord, error) {
	var where []string
	var args []any
	if roleFilter != "" && roleFilter != "all" {
		where = append(where, "p.role = ?")
		args = append(args, project.NormalizeRole(roleFilter))
	}
	if statusFilter != "" && statusFilter != "all" {
		where = append(where, "p.status = ?")
		args = append(args, project.NormalizeStatus(statusFilter))
	}
	q := `
		SELECT p.project_key, p.name, p.root, p.role, p.aliases, p.summary, p.parent_key, p.status, p.realm, p.updated_at,
		       (SELECT COUNT(*) FROM facts f WHERE f.scope = 'project' AND f.project_key = p.project_key AND f.status = 'active')
		FROM projects p`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY p.updated_at DESC, p.name ASC"

	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ProjectRecord
	for rows.Next() {
		var rec ProjectRecord
		if err := rows.Scan(
			&rec.Key, &rec.Name, &rec.Root, &rec.Role, &rec.Aliases,
			&rec.Summary, &rec.ParentKey, &rec.Status, &rec.Realm, &rec.UpdatedAt, &rec.ActiveFacts,
		); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// ListChildProjects returns active child projects belonging to hubKey (matched by parent_key or filesystem containment).
// When onlyWritable is true, strictly returns role='project' and excludes 'reference' and 'hub' entries.
func (s *Store) ListChildProjects(hubKey string, onlyWritable bool) ([]ProjectRecord, error) {
	hub, err := s.GetProjectByKey(hubKey)
	if err != nil {
		return nil, err
	}
	all, err := s.ListProjectRecords("", project.StatusActive)
	if err != nil {
		return nil, err
	}
	var out []ProjectRecord
	for _, rec := range all {
		if rec.Key == hubKey {
			continue
		}
		if onlyWritable && rec.Role != project.RoleProject {
			continue
		}
		if rec.ParentKey == hubKey || (hub.Root != "" && rec.Root != "" && project.IsSubPath(hub.Root, rec.Root)) {
			out = append(out, rec)
		}
	}
	return out, nil
}

// ProjectMatch carries a locally matched project along with whether the matched term
// is distinctive enough to bypass semantic confirmation in decision mode.
type ProjectMatch struct {
	Record         ProjectRecord
	Score          float64
	MatchedTerm    string
	HighConfidence bool
	MatchedByPath  bool
}

// MatchProjectForFilePath resolves a modified/referenced file path to the deepest active
// registered project whose root contains that path (longest-prefix match so child projects
// always win over enclosing hub workspaces).
func (s *Store) MatchProjectForFilePath(filePath string) (ProjectRecord, bool) {
	normFile := normalizePathForMatch(filePath)
	if normFile == "" {
		return ProjectRecord{}, false
	}
	all, err := s.ListProjectRecords("", project.StatusActive)
	if err != nil || len(all) == 0 {
		return ProjectRecord{}, false
	}
	var best ProjectRecord
	bestLen := -1
	for _, rec := range all {
		normRoot := normalizePathForMatch(rec.Root)
		if !pathHasMeaningfulDepth(normRoot) {
			continue
		}
		if normFile == normRoot || strings.HasPrefix(normFile, normRoot+"/") {
			if len(normRoot) > bestLen {
				best = rec
				bestLen = len(normRoot)
			}
		}
	}
	if bestLen < 0 {
		return ProjectRecord{}, false
	}
	return best, true
}

// ambiguousProjectTerms lists common technical nouns that often appear in ordinary coding prompts
// even when the user is NOT referencing a similarly named repository.
var ambiguousProjectTerms = map[string]bool{
	"api": true, "app": true, "bot": true, "chat": true, "cli": true,
	"web": true, "doc": true, "docs": true, "test": true, "sync": true,
	"core": true, "data": true, "auth": true, "note": true, "notes": true,
	"tool": true, "tools": true, "agent": true, "admin": true, "proxy": true,
	"client": true, "server": true, "config": true, "memory": true, "search": true,
	"router": true, "deploy": true, "docker": true, "script": true, "scripts": true,
	"system": true, "window": true, "editor": true, "widget": true, "notion": true,
	"github": true, "python": true, "golang": true, "react": true, "tauri": true,
	"model": true, "bundle": true, "review": true, "feedback": true, "tutorials": true,
}

// MatchProjectsInText performs deterministic, fast local matching of active registered projects
// against user text using root paths, project_key, name, and aliases (word-boundary safe for ASCII, >=2 runes for CJK).
func (s *Store) MatchProjectsInText(text, excludeKey string, limit int) ([]ProjectRecord, error) {
	scored, err := s.MatchProjectsInTextScored(text, excludeKey, limit)
	if err != nil || len(scored) == 0 {
		return nil, err
	}
	out := make([]ProjectRecord, 0, len(scored))
	for _, m := range scored {
		out = append(out, m.Record)
	}
	return out, nil
}

// MatchProjectsInTextScored returns locally matched active projects with match scores and confidence flags.
func (s *Store) MatchProjectsInTextScored(text, excludeKey string, limit int) ([]ProjectMatch, error) {
	if len([]rune(strings.TrimSpace(text))) < 2 {
		return nil, nil
	}
	all, err := s.ListProjectRecords("", project.StatusActive)
	if err != nil {
		return nil, err
	}
	return MatchActiveProjects(all, text, excludeKey, limit), nil
}

// MatchActiveProjects lets local matching and semantic routing use the same
// active registry snapshot within one request.
func MatchActiveProjects(all []ProjectRecord, text, excludeKey string, limit int) []ProjectMatch {
	if limit <= 0 {
		limit = 2
	}
	clean := strings.TrimSpace(redact.StripInjected(text))
	if len([]rune(clean)) < 2 || len(all) == 0 {
		return nil
	}

	pathMatched, textForTermMatch := findLongestPrefixPathMatches(clean, all)
	lowerText := strings.ToLower(textForTermMatch)
	var matches []ProjectMatch

	for _, rec := range all {
		if rec.Key == excludeKey {
			continue
		}
		best := 0.0
		bestTerm := ""
		highConf := false
		byPath := false

		if pathMatched[rec.Key] {
			best = 12.0
			bestTerm = rec.Root
			highConf = true
			byPath = true
		}
		if strings.Contains(lowerText, strings.ToLower(rec.Key)) && 10.0 > best {
			best = 10.0
			bestTerm = rec.Key
			highConf = true
		}
		if s, hc := matchTermScoreConfidence(lowerText, rec.Name); s > best || (s == best && hc && !highConf) {
			best = s
			bestTerm = strings.TrimSpace(rec.Name)
			highConf = hc
		}
		for _, alias := range strings.Split(rec.Aliases, ",") {
			if s, hc := matchTermScoreConfidence(lowerText, alias); s > best || (s == best && hc && !highConf) {
				best = s
				bestTerm = strings.TrimSpace(alias)
				highConf = hc
			}
		}
		if best <= 0 {
			continue
		}
		// Prefer writable projects slightly over hub/reference on tie.
		if rec.Role == project.RoleProject {
			best += 0.2
		}
		matches = append(matches, ProjectMatch{
			Record:         rec,
			Score:          best,
			MatchedTerm:    bestTerm,
			HighConfidence: highConf,
			MatchedByPath:  byPath,
		})
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].MatchedByPath != matches[j].MatchedByPath {
			return matches[i].MatchedByPath
		}
		if matches[i].HighConfidence != matches[j].HighConfidence {
			return matches[i].HighConfidence
		}
		if matches[i].Score != matches[j].Score {
			return matches[i].Score > matches[j].Score
		}
		return matches[i].Record.UpdatedAt > matches[j].Record.UpdatedAt
	})
	if len(matches) > limit {
		matches = matches[:limit]
	}
	return matches
}

func normalizePathForMatch(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "file://") {
		s = s[len("file://"):]
	}
	s = strings.ReplaceAll(s, `\`, "/")
	// Normalize "/C:/..." -> "C:/..."
	if len(s) >= 3 && s[0] == '/' && isASCIILetterByte(s[1]) && s[2] == ':' {
		s = s[1:]
	}
	for strings.Contains(s, "//") {
		s = strings.ReplaceAll(s, "//", "/")
	}
	s = strings.TrimRight(s, "/")
	return strings.ToLower(s)
}

func pathHasMeaningfulDepth(normRoot string) bool {
	if len(normRoot) < 6 {
		return false
	}
	trimmed := normRoot
	if len(trimmed) >= 3 && isASCIILetterByte(trimmed[0]) && trimmed[1] == ':' && trimmed[2] == '/' {
		trimmed = trimmed[3:]
	} else {
		trimmed = strings.TrimPrefix(trimmed, "/")
	}
	parts := 0
	for _, seg := range strings.Split(trimmed, "/") {
		if strings.TrimSpace(seg) != "" {
			parts++
		}
	}
	return parts >= 2
}

// findLongestPrefixPathMatches finds every registered project whose root path appears in text,
// assigning each text occurrence strictly to the deepest (longest) registered project root so
// mentioning a child repo path never falsely matches its enclosing hub workspace.
// It also returns a copy of text with claimed path segments masked out so path components
// (like an enclosing hub directory name or hyphenated prefix) never trigger spurious name/alias hits.
func findLongestPrefixPathMatches(text string, all []ProjectRecord) (map[string]bool, string) {
	normText := strings.ToLower(strings.ReplaceAll(text, `\`, "/"))
	if len(normText) < 6 {
		return nil, text
	}
	type rootEntry struct {
		key      string
		normRoot string
	}
	var entries []rootEntry
	for _, rec := range all {
		nr := normalizePathForMatch(rec.Root)
		if !pathHasMeaningfulDepth(nr) {
			continue
		}
		entries = append(entries, rootEntry{key: rec.Key, normRoot: nr})
	}
	if len(entries) == 0 {
		return nil, text
	}
	sort.Slice(entries, func(i, j int) bool {
		if len(entries[i].normRoot) != len(entries[j].normRoot) {
			return len(entries[i].normRoot) > len(entries[j].normRoot)
		}
		return entries[i].key < entries[j].key
	})

	type span struct{ start, end int }
	var claimed []span
	matched := make(map[string]bool)

	for _, e := range entries {
		root := e.normRoot
		isDriveRoot := len(root) >= 3 && isASCIILetterByte(root[0]) && root[1] == ':' && root[2] == '/'
		searchFrom := 0
		for searchFrom <= len(normText)-len(root) {
			idx := strings.Index(normText[searchFrom:], root)
			if idx < 0 {
				break
			}
			start := searchFrom + idx
			end := start + len(root)
			searchFrom = start + 1

			// Start boundary check
			if start > 0 {
				prev := normText[start-1]
				if isDriveRoot {
					// Allow preceding "/" (e.g. file:///c:/...) or any non-ident delimiter.
					if prev != '/' && isPathIdentByte(prev) {
						continue
					}
				} else {
					if prev == '/' || isPathIdentByte(prev) {
						continue
					}
				}
			}
			// End boundary check: must end at string end, "/", or a non-path-identifier delimiter.
			if end < len(normText) {
				next := normText[end]
				if next != '/' && isPathIdentByte(next) {
					continue
				}
			}
			overlapped := false
			for _, c := range claimed {
				if start < c.end && end > c.start {
					overlapped = true
					break
				}
			}
			if overlapped {
				continue
			}
			claimed = append(claimed, span{start: start, end: end})
			matched[e.key] = true
		}
	}
	if len(claimed) == 0 {
		return matched, text
	}
	masked := []byte(normText)
	for _, c := range claimed {
		// Mask the claimed root plus any immediately attached subpath segment (/foo/bar.go)
		// so directory/file names inside an owned path do not trigger unrelated repo name hits.
		maskEnd := c.end
		for maskEnd < len(masked) && (masked[maskEnd] == '/' || isPathIdentByte(masked[maskEnd])) {
			maskEnd++
		}
		for i := c.start; i < maskEnd; i++ {
			masked[i] = ' '
		}
	}
	return matched, string(masked)
}

func isASCIILetterByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isPathIdentByte(b byte) bool {
	return isASCIILetterByte(b) || (b >= '0' && b <= '9') || b == '_' || b == '-' || b == '.'
}

func matchTermScoreConfidence(lowerText, rawTerm string) (float64, bool) {
	term := strings.ToLower(strings.TrimSpace(rawTerm))
	if term == "" {
		return 0, false
	}
	runes := []rune(term)
	if len(runes) < 2 {
		return 0, false
	}
	if isASCIIIdentifier(term) {
		if isAllDigits(term) {
			if len(term) < 4 {
				return 0, false
			}
			if containsWordBoundary(lowerText, term) {
				// Pure numeric service/port IDs (e.g., 20045) are always weak hints in decision mode
				// so Jev confirms whether the user is referencing the project rather than an unrelated number.
				return 5.0 + float64(len(term))*0.05, false
			}
			return 0, false
		}
		if len(term) < 3 {
			return 0, false
		}
		if containsWordBoundary(lowerText, term) {
			score := 5.0 + float64(len(term))*0.05
			hasSeparator := strings.ContainsAny(term, "-_/.")
			highConf := !ambiguousProjectTerms[term] && (hasSeparator || len(term) >= 6)
			return score, highConf
		}
		return 0, false
	}
	// CJK / mixed term: require >= 2 runes direct containment; >= 3 runes counts as high-confidence.
	if strings.Contains(lowerText, term) {
		return 6.0 + float64(len(runes))*0.1, len(runes) >= 3
	}
	return 0, false
}

func isASCIIIdentifier(s string) bool {
	for _, r := range s {
		if r > unicode.MaxASCII {
			return false
		}
	}
	return true
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func containsWordBoundary(haystack, needle string) bool {
	start := 0
	for {
		idx := strings.Index(haystack[start:], needle)
		if idx < 0 {
			return false
		}
		pos := start + idx
		beforeOK := pos == 0 || !isASCIIWordByte(haystack[pos-1])
		afterPos := pos + len(needle)
		afterOK := afterPos == len(haystack) || !isASCIIWordByte(haystack[afterPos])
		if beforeOK && afterOK {
			return true
		}
		start = pos + 1
	}
}

func isASCIIWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func (s *Store) findEnclosingHubKey(childRoot, childKey string) string {
	if strings.TrimSpace(childRoot) == "" {
		return ""
	}
	hubs, err := s.ListProjectRecords(project.RoleHub, project.StatusActive)
	if err != nil {
		return ""
	}
	bestKey := ""
	bestLen := 0
	for _, h := range hubs {
		if h.Key == childKey || h.Root == "" {
			continue
		}
		if project.IsSubPath(h.Root, childRoot) && len(h.Root) > bestLen {
			bestKey = h.Key
			bestLen = len(h.Root)
		}
	}
	return bestKey
}

func (s *Store) backfillHubChildren(hubKey, hubRoot string) {
	all, err := s.ListProjectRecords("", project.StatusActive)
	if err != nil {
		return
	}
	for _, rec := range all {
		if rec.Key == hubKey || rec.Role == project.RoleHub || rec.ParentKey != "" {
			continue
		}
		if rec.Root != "" && project.IsSubPath(hubRoot, rec.Root) {
			_, _ = s.db.Exec(`UPDATE projects SET parent_key = ? WHERE project_key = ?`, hubKey, rec.Key)
		}
	}
}

// SearchMultiProject performs local hybrid retrieval across an explicit allow-list of project keys
// (plus optional global scope), used for explicit cross-project recall.
func (s *Store) SearchMultiProject(ctx context.Context, primaryProjectKey string, extraProjectKeys []string, includeGlobal bool, query string, limit int) ([]Fact, error) {
	if limit <= 0 {
		limit = 3
	}
	keys := dedupeNonEmptyStrings(append([]string{primaryProjectKey}, extraProjectKeys...))
	if len(keys) == 0 && !includeGlobal {
		return nil, nil
	}
	tokens := extractQueryTokens(query)
	if len(tokens) == 0 {
		return nil, nil
	}

	scopeClause, scopeArgs := buildProjectScopeClause("f.", keys, includeGlobal)
	candidates := make(map[string]Fact)

	var ftsTerms []string
	for _, tok := range tokens {
		if len([]rune(tok)) >= 3 {
			escaped := strings.ReplaceAll(tok, `"`, `""`)
			ftsTerms = append(ftsTerms, `"`+escaped+`"`)
		}
	}
	if len(ftsTerms) > 0 {
		ftsQuery := strings.Join(ftsTerms, " OR ")
		args := []any{ftsQuery}
		args = append(args, scopeArgs...)
		args = append(args, limit*6)
		rows, err := s.db.QueryContext(ctx, `
			SELECT `+fFactColumns+`, bm25(facts_fts)
			FROM facts_fts
			JOIN facts f ON f.rowid = facts_fts.rowid
			WHERE facts_fts MATCH ?
			  AND f.status = 'active'
			  AND (`+scopeClause+`)
			LIMIT ?
		`, args...)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var f Fact
				var rank float64
				if scanErr := rows.Scan(append(factScanDest(&f), &rank)...); scanErr == nil {
					f.Score = -rank
					candidates[f.ID] = f
				}
			}
		}
	}

	if len(candidates) < limit {
		plainScopeClause, plainScopeArgs := buildProjectScopeClause("", keys, includeGlobal)
		var likeClauses []string
		var args []any
		args = append(args, plainScopeArgs...)
		maxLikeTokens := 6
		if len(tokens) < maxLikeTokens {
			maxLikeTokens = len(tokens)
		}
		for _, tok := range tokens[:maxLikeTokens] {
			likeClauses = append(likeClauses, "(lower(content) LIKE ? OR lower(tags) LIKE ?)")
			pat := "%" + strings.ToLower(tok) + "%"
			args = append(args, pat, pat)
		}
		if len(likeClauses) > 0 {
			sqlStr := `
				SELECT ` + factColumns + `
				FROM facts
				WHERE status = 'active'
				  AND (` + plainScopeClause + `)
				  AND (` + strings.Join(likeClauses, " OR ") + `)
				ORDER BY updated_at DESC
				LIMIT ?
			`
			args = append(args, limit*6)
			rows, err := s.db.QueryContext(ctx, sqlStr, args...)
			if err == nil {
				defer rows.Close()
				if list, scanErr := scanFacts(rows); scanErr == nil {
					for _, f := range list {
						if _, exists := candidates[f.ID]; !exists {
							candidates[f.ID] = f
						}
					}
				}
			}
		}
	}

	extraSet := make(map[string]bool, len(extraProjectKeys))
	for _, k := range extraProjectKeys {
		if k != "" && k != primaryProjectKey {
			extraSet[k] = true
		}
	}

	return rankCandidateFacts(candidates, tokens, primaryProjectKey, extraSet, limit), nil
}

// ListActiveFactsForProjects fetches active facts across an explicit set of project keys (and optional global scope).
func (s *Store) ListActiveFactsForProjects(projectKeys []string, includeGlobal bool, limit int) ([]Fact, error) {
	if limit <= 0 {
		limit = 80
	}
	keys := dedupeNonEmptyStrings(projectKeys)
	if len(keys) == 0 && !includeGlobal {
		return nil, nil
	}
	scopeClause, scopeArgs := buildProjectScopeClause("", keys, includeGlobal)
	args := append(scopeArgs, limit)
	rows, err := s.db.Query(`
		SELECT `+factColumns+`
		FROM facts
		WHERE status = 'active' AND (`+scopeClause+`)
		ORDER BY updated_at DESC
		LIMIT ?
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanFacts(rows)
}

func buildProjectScopeClause(prefix string, keys []string, includeGlobal bool) (string, []any) {
	var parts []string
	var args []any
	if includeGlobal {
		parts = append(parts, prefix+"scope = 'global'")
	}
	if len(keys) > 0 {
		placeholders := make([]string, len(keys))
		for i, k := range keys {
			placeholders[i] = "?"
			args = append(args, k)
		}
		parts = append(parts, fmt.Sprintf("(%sscope = 'project' AND %sproject_key IN (%s))", prefix, prefix, strings.Join(placeholders, ",")))
	}
	return strings.Join(parts, " OR "), args
}

func dedupeNonEmptyStrings(items []string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, it := range items {
		t := strings.TrimSpace(it)
		if t == "" || t == ScopeGlobal || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

// PruneAction describes one registry hygiene operation performed (or previewed) by PruneProjects.
type PruneAction struct {
	ProjectKey  string `json:"project_key"`
	Name        string `json:"name"`
	Root        string `json:"root"`
	Reason      string `json:"reason"` // ephemeral | missing_root
	Action      string `json:"action"` // remove | archive
	ActiveFacts int64  `json:"active_facts"`
}

// PruneProjects removes ephemeral scratch/chat-session projects and cleans up missing-root entries
// (archiving missing-root projects that still hold active facts instead of deleting user knowledge).
func (s *Store) PruneProjects(dryRun bool) ([]PruneAction, error) {
	records, err := s.ListProjectRecords("all", "all")
	if err != nil {
		return nil, err
	}
	var actions []PruneAction
	now := time.Now().Unix()
	for _, rec := range records {
		isEphemeral := project.IsEphemeralPath(rec.Root)
		missingRoot := false
		if !isEphemeral && strings.TrimSpace(rec.Root) != "" {
			if _, statErr := os.Stat(rec.Root); errors.Is(statErr, os.ErrNotExist) {
				missingRoot = true
			}
		}
		if !isEphemeral && !missingRoot {
			continue
		}

		act := PruneAction{
			ProjectKey:  rec.Key,
			Name:        rec.Name,
			Root:        rec.Root,
			ActiveFacts: rec.ActiveFacts,
		}
		if isEphemeral {
			act.Reason = "ephemeral"
			act.Action = "remove"
		} else {
			act.Reason = "missing_root"
			if rec.ActiveFacts == 0 {
				act.Action = "remove"
			} else {
				if rec.Status == project.StatusArchived {
					continue
				}
				act.Action = "archive"
			}
		}
		actions = append(actions, act)
		if dryRun {
			continue
		}
		if act.Action == "remove" {
			if _, err := s.db.Exec(`DELETE FROM facts WHERE scope = 'project' AND project_key = ?`, rec.Key); err != nil {
				return actions, err
			}
			if _, err := s.db.Exec(`UPDATE capture_queue SET processed = 1 WHERE processed = 0 AND project_key = ?`, rec.Key); err != nil {
				return actions, err
			}
			if _, err := s.db.Exec(`DELETE FROM projects WHERE project_key = ?`, rec.Key); err != nil {
				return actions, err
			}
			if s.homeDir != "" {
				_ = os.RemoveAll(filepath.Dir(ProjectNotesPath(s.homeDir, rec.Key)))
			}
		} else if act.Action == "archive" {
			if _, err := s.db.Exec(`UPDATE projects SET status = ?, updated_at = ? WHERE project_key = ?`, project.StatusArchived, now, rec.Key); err != nil {
				return actions, err
			}
		}
	}
	return actions, nil
}
