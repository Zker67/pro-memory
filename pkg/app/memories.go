package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/ops"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/recall"
	"github.com/Zker67/pro-memory/internal/store"
)

// ProjectInfo is a registered project with where its notes live.
type ProjectInfo struct {
	ProjectRecord
	Mode    string `json:"mode"`    // repo | local
	Missing bool   `json:"missing"` // the root directory no longer exists
}

// Projects lists every registered project, whatever its role or status.
func (s *Service) Projects() ([]ProjectInfo, error) {
	recs, err := s.st.ListProjectRecords("all", "all")
	if err != nil {
		return nil, err
	}
	out := make([]ProjectInfo, 0, len(recs))
	for _, r := range recs {
		info := ProjectInfo{ProjectRecord: r, Mode: "local"}
		if store.IsRepoSynced(r.Identity()) {
			info.Mode = "repo"
		}
		if r.Root != "" {
			if _, err := os.Stat(r.Root); errors.Is(err, os.ErrNotExist) {
				info.Missing = true
			}
		}
		out = append(out, info)
	}
	return out, nil
}

// ActiveGlobalCount avoids a complete statistics pass when reloading the title bar.
func (s *Service) ActiveGlobalCount() (int64, error) { return s.st.ActiveGlobalCount() }

// Stats counts facts, queues and recall attribution (projectKey "" for all projects).
func (s *Service) Stats(projectKey string) (Stats, error) {
	return s.st.StatsForConfig(projectKey, s.Config())
}

func (s *Service) identity(key string) (project.Identity, error) {
	if key == "" || key == GlobalKey {
		return project.Identity{}, nil
	}
	rec, err := s.st.GetProjectByKey(key)
	if err != nil {
		return project.Identity{}, fmt.Errorf("project %q is not registered: %w", key, err)
	}
	return rec.Identity(), nil
}

// NotesDoc is a bounded Markdown note as stored on disk.
type NotesDoc struct {
	Key      string `json:"key"`
	Title    string `json:"title"`
	Path     string `json:"path"`
	Mode     string `json:"mode"` // global | local | repo
	Content  string `json:"content"`
	SHA256   string `json:"sha256"` // of the file's bytes, "" when missing
	MaxLines int    `json:"max_lines"`
	MaxBytes int    `json:"max_bytes"`
}

func (s *Service) notesTarget(key string) (NotesDoc, project.Identity, error) {
	cfg := s.Config()
	if key == "" || key == GlobalKey {
		return NotesDoc{
			Key: GlobalKey, Title: "Global Profile", Mode: "global", Path: store.GlobalProfilePath(s.home),
			MaxLines: cfg.Limits.GlobalProfileMaxLines, MaxBytes: cfg.Limits.GlobalProfileMaxBytes,
		}, project.Identity{}, nil
	}
	id, err := s.identity(key)
	if err != nil {
		return NotesDoc{}, id, err
	}
	path, mode := store.ResolveProjectNotesPath(s.home, id)
	return NotesDoc{
		Key: key, Title: id.Name, Mode: mode, Path: path,
		MaxLines: cfg.Limits.ProjectNotesMaxLines, MaxBytes: cfg.Limits.ProjectNotesMaxBytes,
	}, id, nil
}

func snapshotLabel(key string) string {
	if key == "" || key == GlobalKey {
		return "global-profile"
	}
	return "project-" + key
}

// stripManagedHeader hides the anti-reread comment repo-mode notes carry; saving adds it back.
func stripManagedHeader(text string) string {
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), store.NotesManagedHeader))
}

// NotesPath is where the note key lives (a repo-mode project's is inside its repository).
func (s *Service) NotesPath(key string) string {
	doc, _, err := s.notesTarget(key)
	if err != nil {
		return ""
	}
	return doc.Path
}

// Notes reads the global profile (GlobalKey) or a project's notes.md.
func (s *Service) Notes(key string) (NotesDoc, error) {
	doc, _, err := s.notesTarget(key)
	if err != nil {
		return doc, err
	}
	raw, err := os.ReadFile(doc.Path)
	switch {
	case err == nil:
		doc.SHA256 = store.HashBytes(raw)
		doc.Content = stripManagedHeader(string(raw))
	case !errors.Is(err, os.ErrNotExist):
		return doc, err
	}
	return doc, nil
}

// ConflictError reports that the note changed on disk (a sync, the CLI) since it was loaded.
type ConflictError struct{ Latest NotesDoc }

func (e *ConflictError) Error() string { return "notes changed on disk since they were loaded" }

// Measure is how much of a note's budget a draft takes, measured as the bounded writer counts.
type Measure struct {
	Lines, Bytes       int
	MaxLines, MaxBytes int
	// Kept is what saving writes (capped at both budgets); Truncated tells whether the cap cut anything.
	Kept      string
	Truncated bool
}

// MeasureNotes measures a draft of the note key.
func (s *Service) MeasureNotes(key, draft string) Measure {
	doc, _, err := s.notesTarget(key)
	if err != nil {
		return Measure{}
	}
	text := draft
	if doc.Mode == "repo" && strings.TrimSpace(draft) != "" {
		text = store.NotesManagedHeader + "\n\n" + strings.TrimSpace(draft)
	}
	m := Measure{MaxLines: doc.MaxLines, MaxBytes: doc.MaxBytes}
	m.Lines, m.Bytes = store.MeasureMarkdown(text)
	kept, keptLines := store.BoundMarkdown(text, doc.MaxLines, doc.MaxBytes)
	m.Kept = stripManagedHeader(kept)
	m.Truncated = keptLines < m.Lines || (m.Lines > 0 && len(kept) < m.Bytes)
	return m
}

// SaveNotes writes a note after snapshotting the current file. baseSHA is the SHA256 the draft was
// loaded with: when the file changed since, nothing is written and a *ConflictError carries the
// latest note. Pass force to overwrite anyway.
func (s *Service) SaveNotes(key, content, baseSHA string, force bool) (NotesDoc, error) {
	latest, err := s.Notes(key)
	if err != nil {
		return latest, err
	}
	if !force && latest.SHA256 != baseSHA {
		return latest, &ConflictError{Latest: latest}
	}
	doc, id, err := s.notesTarget(key)
	if err != nil {
		return doc, err
	}
	if err := store.SnapshotFile(s.home, snapshotLabel(key), doc.Path, 5); err != nil {
		return doc, fmt.Errorf("snapshot before save: %w", err)
	}
	if doc.Mode == "global" {
		if _, err := store.WriteBoundedMarkdownWithBytes(doc.Path, content, doc.MaxLines, doc.MaxBytes); err != nil {
			return doc, err
		}
	} else if _, _, err := s.st.WriteProjectNotesWithBytes(id, content, doc.MaxLines, doc.MaxBytes); err != nil {
		return doc, err
	}
	return s.Notes(key)
}

// Snapshots lists the rolling snapshots of a note, newest first.
func (s *Service) Snapshots(key string) ([]SnapshotInfo, error) {
	return store.ListSnapshots(s.home, snapshotLabel(key))
}

// ReadSnapshot reads one snapshot of the note key.
func (s *Service) ReadSnapshot(key, name string) (string, error) {
	snaps, err := s.Snapshots(key)
	if err != nil {
		return "", err
	}
	for _, sn := range snaps {
		if sn.Name == filepath.Base(name) {
			raw, err := os.ReadFile(sn.Path)
			if err != nil {
				return "", err
			}
			return stripManagedHeader(string(raw)), nil
		}
	}
	return "", fmt.Errorf("snapshot %q not found", name)
}

// RestoreSnapshot writes a snapshot back over the note, snapshotting the current version first.
func (s *Service) RestoreSnapshot(key, name, baseSHA string) (NotesDoc, error) {
	text, err := s.ReadSnapshot(key, name)
	if err != nil {
		return NotesDoc{}, err
	}
	return s.SaveNotes(key, text, baseSHA, false)
}

// BootIndex is the catalog of extra facts SessionStart appends after notes (draft) for a project;
// "" for the global profile or when the slot is disabled.
func (s *Service) BootIndex(key, draft string) string {
	if key == "" || key == GlobalKey {
		return ""
	}
	id, err := s.identity(key)
	if err != nil {
		return ""
	}
	cfg := s.Config()
	return s.st.BuildBootIndexSection(id, draft, cfg.Limits.ProjectIndexMaxLines, cfg.Limits.ProjectIndexMaxBytes, time.Now().Unix())
}

// FactFilter selects facts of one scope.
type FactFilter struct {
	Key string // GlobalKey or a project key
	// Status is active, expired (active planned facts past their TTL), superseded or deleted.
	Status   string
	Category string // "" for every category
	Limit    int
}

// Facts lists facts newest first.
func (s *Service) Facts(f FactFilter) ([]Fact, error) {
	scope, key := store.ScopeProject, f.Key
	if key == "" || key == GlobalKey {
		scope, key = store.ScopeGlobal, ""
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 1000
	}
	status := f.Status
	if status == "" || status == "expired" {
		status = store.StatusActive
	}
	facts, err := s.st.ListFacts(scope, key, status, limit)
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	out := facts[:0]
	for _, fa := range facts {
		if f.Status == "expired" && !fa.IsExpiredPlanned(now) {
			continue
		}
		if f.Category != "" && fa.Category != f.Category {
			continue
		}
		out = append(out, fa)
	}
	return out, nil
}

// AddFact records a manual fact in the global profile (GlobalKey) or a project, as `pro-memory add`.
func (s *Service) AddFact(key, category, tags, content string) (Fact, error) {
	content = strings.TrimSpace(content)
	if content == "" {
		return Fact{}, errors.New("content is empty")
	}
	id, err := s.identity(key)
	if err != nil {
		return Fact{}, err
	}
	return ops.AddFact(s.st, s.Config(), id, category, strings.TrimSpace(tags), content)
}

// VerifyFact marks a fact as re-verified; a planned fact's TTL restarts from today.
func (s *Service) VerifyFact(id string) ([]Fact, error) {
	cfg := s.Config()
	return ops.Verify(s.st, cfg, id, cfg.Sync.PlannedTTLDays)
}

// ForgetFact tombstones a fact so sync will not bring it back for the tombstone period.
func (s *Service) ForgetFact(id string) ([]Fact, error) {
	return ops.Forget(s.st, s.Config(), id)
}

// ExactSearch matches a literal string (an IP, a port, a config key) in ids, tags and contents of the
// scope key plus the global profile, or of every project the realm rules allow.
func (s *Service) ExactSearch(ctx context.Context, key, query string, allProjects bool, offset, limit int) (ExactSearchResult, error) {
	if key == GlobalKey {
		key = ""
	}
	return ops.ExactSearch(ctx, s.st, s.Config(), key, query, limit, offset, allProjects)
}

// ExactQueryProblem explains why a literal query cannot run, "" when it can.
func ExactQueryProblem(query string) string {
	q := strings.TrimSpace(query)
	switch {
	case q == "":
		return "empty"
	case store.IsExactQueryTooShort(q):
		return "too_short"
	}
	return ""
}

// LooksNatural tells whether a query reads like a sentence, for which recall suits better than a
// literal match.
func LooksNatural(query string) bool { return store.ShouldHintHybridFallback(strings.TrimSpace(query)) }

// RecallOptions configures Recall.
type RecallOptions struct {
	Key   string
	Query string
	// Mode is local or decision; "" uses the configured mode.
	Mode         string
	CrossProject bool
	Limit        int
}

// Recall runs the same recall as `pro-memory search` (score floor off, a longer decision timeout).
func (s *Service) Recall(ctx context.Context, o RecallOptions) (RecallResult, error) {
	cfg := s.Config()
	cfg.Injection.MinScore = 0
	cfg.Recall.CrossProject = o.CrossProject
	mode := o.Mode
	if mode == "" {
		mode = cfg.Recall.Mode
	}
	if mode == "decision" && cfg.Recall.TimeoutMS < 3000 {
		cfg.Recall.TimeoutMS = 3000
	}
	limit := o.Limit
	if limit <= 0 {
		limit = 10
	}
	key := o.Key
	if key == GlobalKey {
		key = ""
	}
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	return recall.NewEngine(s.home, cfg, s.st).Recall(ctx, key, strings.TrimSpace(o.Query), limit, nil, "", o.Mode)
}

// MemoryRoot is the directory holding the local notes.
func (s *Service) MemoryRoot() string { return config.MemoryRoot(s.home) }
