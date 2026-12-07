package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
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

func (s *Store) upsertProjectIdentity(id project.Identity) error {
	if id.Key == "" || id.Key == ScopeGlobal {
		return nil
	}
	now := time.Now().Unix()
	var existing ProjectRecord
	err := s.db.QueryRow(`
		SELECT project_key, name, root, role, aliases, summary, parent_key, status, updated_at
		FROM projects WHERE project_key = ?
	`, id.Key).Scan(
		&existing.Key, &existing.Name, &existing.Root, &existing.Role,
		&existing.Aliases, &existing.Summary, &existing.ParentKey, &existing.Status, &existing.UpdatedAt,
	)

	if errors.Is(err, sql.ErrNoRows) {
		hints := project.Inspect(id.Root)
		parentKey := s.findEnclosingHubKey(id.Root, id.Key)
		_, insErr := s.db.Exec(`
			INSERT INTO projects(project_key, name, root, role, aliases, summary, parent_key, status, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, id.Key, id.Name, id.Root, project.RoleProject, project.NormalizeAliases(hints.Aliases...), hints.Summary, parentKey, project.StatusActive, now)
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

	_, err = s.db.Exec(`
		UPDATE projects
		SET name = ?, root = ?, aliases = ?, summary = ?, parent_key = ?, updated_at = ?
		WHERE project_key = ?
	`, id.Name, id.Root, aliases, summary, parentKey, now, id.Key)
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
	rec.UpdatedAt = time.Now().Unix()

	_, err := s.db.Exec(`
		INSERT INTO projects(project_key, name, root, role, aliases, summary, parent_key, status, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(project_key) DO UPDATE SET
			name = excluded.name,
			root = excluded.root,
			role = excluded.role,
			aliases = excluded.aliases,
			summary = excluded.summary,
			parent_key = excluded.parent_key,
			status = excluded.status,
			updated_at = excluded.updated_at
	`, rec.Key, rec.Name, rec.Root, rec.Role, rec.Aliases, rec.Summary, rec.ParentKey, rec.Status, rec.UpdatedAt)
	if err != nil {
		return ProjectRecord{}, err
	}
	// If this record just became a hub, backfill parent_key for any existing registered child projects lacking one.
	if rec.Role == project.RoleHub && rec.Root != "" {
		s.backfillHubChildren(rec.Key, rec.Root)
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
		SELECT p.project_key, p.name, p.root, p.role, p.aliases, p.summary, p.parent_key, p.status, p.updated_at,
		       (SELECT COUNT(*) FROM facts f WHERE f.scope = 'project' AND f.project_key = p.project_key AND f.status = 'active')
		FROM projects p
		WHERE p.project_key = ?
	`, projectKey).Scan(
		&rec.Key, &rec.Name, &rec.Root, &rec.Role, &rec.Aliases,
		&rec.Summary, &rec.ParentKey, &rec.Status, &rec.UpdatedAt, &rec.ActiveFacts,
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
		SELECT p.project_key, p.name, p.root, p.role, p.aliases, p.summary, p.parent_key, p.status, p.updated_at,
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
			&rec.Summary, &rec.ParentKey, &rec.Status, &rec.UpdatedAt, &rec.ActiveFacts,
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

// MatchProjectsInText performs deterministic, fast local matching of active registered projects
// against user text using project_key, name, and aliases (word-boundary safe for ASCII, >=2 runes for CJK).
func (s *Store) MatchProjectsInText(text, excludeKey string, limit int) ([]ProjectRecord, error) {
	if limit <= 0 {
		limit = 2
	}
	clean := strings.TrimSpace(redact.StripInjected(text))
	if len([]rune(clean)) < 2 {
		return nil, nil
	}
	all, err := s.ListProjectRecords("", project.StatusActive)
	if err != nil || len(all) == 0 {
		return nil, err
	}

	lowerText := strings.ToLower(clean)
	type scoredProj struct {
		rec   ProjectRecord
		score float64
	}
	var matches []scoredProj

	for _, rec := range all {
		if rec.Key == excludeKey {
			continue
		}
		best := 0.0
		if strings.Contains(lowerText, strings.ToLower(rec.Key)) {
			best = 10.0
		}
		if s := matchTermScore(lowerText, rec.Name); s > best {
			best = s
		}
		for _, alias := range strings.Split(rec.Aliases, ",") {
			if s := matchTermScore(lowerText, alias); s > best {
				best = s
			}
		}
		if best <= 0 {
			continue
		}
		// Prefer writable projects slightly over hub/reference on tie.
		if rec.Role == project.RoleProject {
			best += 0.2
		}
		matches = append(matches, scoredProj{rec: rec, score: best})
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		return matches[i].rec.UpdatedAt > matches[j].rec.UpdatedAt
	})
	if len(matches) > limit {
		matches = matches[:limit]
	}
	out := make([]ProjectRecord, 0, len(matches))
	for _, m := range matches {
		out = append(out, m.rec)
	}
	return out, nil
}

func matchTermScore(lowerText, rawTerm string) float64 {
	term := strings.ToLower(strings.TrimSpace(rawTerm))
	if term == "" {
		return 0
	}
	runes := []rune(term)
	if len(runes) < 2 {
		return 0
	}
	if isASCIIIdentifier(term) {
		if len(term) < 3 {
			return 0
		}
		if containsWordBoundary(lowerText, term) {
			return 5.0 + float64(len(term))*0.05
		}
		return 0
	}
	// CJK / mixed term: require >= 2 runes direct containment.
	if strings.Contains(lowerText, term) {
		return 6.0 + float64(len(runes))*0.1
	}
	return 0
}

func isASCIIIdentifier(s string) bool {
	for _, r := range s {
		if r > unicode.MaxASCII {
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
			SELECT f.id, f.scope, f.project_key, f.category, f.content, f.tags, f.status, f.superseded_by, f.source, f.confidence, f.created_at, f.updated_at, bm25(facts_fts)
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
				if scanErr := rows.Scan(
					&f.ID, &f.Scope, &f.ProjectKey, &f.Category, &f.Content, &f.Tags,
					&f.Status, &f.SupersededBy, &f.Source, &f.Confidence, &f.CreatedAt, &f.UpdatedAt, &rank,
				); scanErr == nil {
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
				SELECT id, scope, project_key, category, content, tags, status, superseded_by, source, confidence, created_at, updated_at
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

	now := float64(time.Now().Unix())
	ranked := make([]Fact, 0, len(candidates))
	for _, f := range candidates {
		lower := strings.ToLower(f.Content + " " + f.Tags)
		hit := 0.0
		for _, tok := range tokens {
			if strings.Contains(lower, strings.ToLower(tok)) {
				hit += 1.0
			}
		}
		if hit == 0 && f.Score == 0 {
			continue
		}
		score := f.Score + hit*2.0
		if f.Scope == ScopeProject && f.ProjectKey == primaryProjectKey {
			score += 1.5
		} else if f.Scope == ScopeProject && extraSet[f.ProjectKey] {
			// Explicitly routed target project gets comparable locality bonus.
			score += 1.3
		}
		ageDays := (now - float64(f.UpdatedAt)) / 86400.0
		if ageDays < 0 {
			ageDays = 0
		}
		score += 1.0 / (1.0 + ageDays/30.0)
		f.Score = score
		ranked = append(ranked, f)
	}

	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].Score != ranked[j].Score {
			return ranked[i].Score > ranked[j].Score
		}
		return ranked[i].UpdatedAt > ranked[j].UpdatedAt
	})
	if len(ranked) > limit {
		ranked = ranked[:limit]
	}
	return ranked, nil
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
		SELECT id, scope, project_key, category, content, tags, status, superseded_by, source, confidence, created_at, updated_at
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
