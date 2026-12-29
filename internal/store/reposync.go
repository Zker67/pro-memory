package store

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
)

const (
	RepoDirName        = ".pro-memory"
	RepoNotesFileName  = "notes.md"
	RepoFactsFileName  = "facts.jsonl"
	NotesManagedHeader = "<!-- Managed by pro-memory. If <pro-memory-context> is already present in this session, DO NOT re-read this file manually. -->"
)

type RepoSyncResult struct {
	Mode          string `json:"mode"` // repo | local
	RepoDir       string `json:"repo_dir,omitempty"`
	NotesPath     string `json:"notes_path"`
	FactsPath     string `json:"facts_path,omitempty"`
	SHA256        string `json:"sha256,omitempty"`
	Changed       bool   `json:"changed"`
	ImportedFacts int    `json:"imported_facts"`
	ExportedFacts int    `json:"exported_facts"`
}

func RepoMemoryDir(projectRoot string) string {
	if strings.TrimSpace(projectRoot) == "" {
		return ""
	}
	return filepath.Join(projectRoot, RepoDirName)
}

func RepoNotesPath(projectRoot string) string {
	return filepath.Join(RepoMemoryDir(projectRoot), RepoNotesFileName)
}

func RepoFactsPath(projectRoot string) string {
	return filepath.Join(RepoMemoryDir(projectRoot), RepoFactsFileName)
}

// IsRepoSynced reports whether the project opts into Git-tracked cross-machine memory via .pro-memory/.
func IsRepoSynced(proj project.Identity) bool {
	if proj.Root == "" || proj.Key == "" || proj.Key == ScopeGlobal {
		return false
	}
	info, err := os.Stat(RepoMemoryDir(proj.Root))
	return err == nil && info.IsDir()
}

// ResolveProjectNotesPath returns <projectRoot>/.pro-memory/notes.md in repo mode,
// or ~/.pro-memory/memory/projects/<key>/notes.md in local mode.
func ResolveProjectNotesPath(homeDir string, proj project.Identity) (path string, mode string) {
	if IsRepoSynced(proj) {
		return RepoNotesPath(proj.Root), "repo"
	}
	return ProjectNotesPath(homeDir, proj.Key), "local"
}

// WriteProjectNotes writes the bounded project notes to the active target (repo or local),
// prepending the anti-reread header when writing inside a Git-tracked .pro-memory/ folder.
func (s *Store) WriteProjectNotes(proj project.Identity, content string, maxLines int) (string, int, error) {
	return s.WriteProjectNotesWithBytes(proj, content, maxLines, config.DefaultProjectMaxBytes)
}

// WriteProjectNotesWithBytes writes bounded project notes enforcing both maxLines and maxBytes.
func (s *Store) WriteProjectNotesWithBytes(proj project.Identity, content string, maxLines, maxBytes int) (string, int, error) {
	targetPath, mode := ResolveProjectNotesPath(s.homeDir, proj)
	body := strings.TrimSpace(content)
	if mode == "repo" && body != "" && !strings.Contains(body, NotesManagedHeader) {
		body = NotesManagedHeader + "\n\n" + body
	}
	n, err := WriteBoundedMarkdownWithBytes(targetPath, body, maxLines, maxBytes)
	if err != nil {
		return targetPath, 0, err
	}
	// Mirror a local copy as cache too when in repo mode so status/backup stay consistent.
	if mode == "repo" {
		_, _ = WriteBoundedMarkdownWithBytes(ProjectNotesPath(s.homeDir, proj.Key), body, maxLines, maxBytes)
	}
	return targetPath, n, nil
}

// PullRepoIntoStore checks .pro-memory/facts.jsonl by SHA-256 fingerprint.
// If unchanged since last sync, returns immediately with Changed=false (zero parsing).
// If changed (e.g. after `git pull` on another machine), merges facts into SQLite FTS5.
func (s *Store) PullRepoIntoStore(proj project.Identity) (RepoSyncResult, error) {
	res := RepoSyncResult{
		Mode:      "local",
		NotesPath: ProjectNotesPath(s.homeDir, proj.Key),
	}
	if !IsRepoSynced(proj) {
		return res, nil
	}
	res.Mode = "repo"
	res.RepoDir = RepoMemoryDir(proj.Root)
	res.NotesPath = RepoNotesPath(proj.Root)
	res.FactsPath = RepoFactsPath(proj.Root)

	raw, err := os.ReadFile(res.FactsPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return res, nil
		}
		return res, fmt.Errorf("read repo facts %s: %w", res.FactsPath, err)
	}
	hash := HashBytes(raw)
	res.SHA256 = hash

	prevHash, err := s.GetFileHash(res.FactsPath)
	if err == nil && prevHash == hash {
		return res, nil
	}

	res.Changed = true
	if err := s.UpsertProject(proj); err != nil {
		return res, err
	}
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	imported := 0
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var f Fact
		if err := json.Unmarshal([]byte(line), &f); err != nil {
			continue
		}
		// Always bind imported project facts to the resolved local project key so repo moves/clones still match.
		f.Scope = ScopeProject
		f.ProjectKey = proj.Key
		// A cloned repository is not another independent user statement.
		if f.Source == SourceUserPreference {
			f.Source = "repo_sync"
		}
		merged, err := s.UpsertFactFromSync(f)
		if err == nil && merged {
			imported++
		}
	}
	if err := scanner.Err(); err != nil {
		return res, err
	}
	res.ImportedFacts = imported
	if err := s.SetFileHash(res.FactsPath, hash); err != nil {
		return res, err
	}
	return res, nil
}

// ExportProjectToRepo writes deterministic .pro-memory/facts.jsonl and bounded .pro-memory/notes.md
// inside projectRoot so another machine gets the latest project memories via git pull.
func (s *Store) ExportProjectToRepo(proj project.Identity, projectMaxLines int) (RepoSyncResult, error) {
	if proj.Root == "" || proj.Key == "" || proj.Key == ScopeGlobal {
		return RepoSyncResult{Mode: "local"}, errors.New("valid project directory is required for repo mode")
	}
	repoDir := RepoMemoryDir(proj.Root)
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		return RepoSyncResult{}, fmt.Errorf("create %s: %w", repoDir, err)
	}
	if err := s.UpsertProject(proj); err != nil {
		return RepoSyncResult{}, err
	}

	facts, err := s.ListAllProjectFactsForExport(proj.Key)
	if err != nil {
		return RepoSyncResult{}, err
	}

	var buf bytes.Buffer
	for _, f := range facts {
		// Omit machine-specific ProjectKey hash in exported JSONL? Keep stable key blank so clones on other paths stay clean.
		exportFact := f
		exportFact.ProjectKey = ""
		exportFact.Score = 0
		// Recall counters are machine-local; exporting them would churn git diffs on every recall.
		exportFact.RecalledCount = 0
		exportFact.UsedCount = 0
		exportFact.LastRecalledAt = 0
		line, err := json.Marshal(exportFact)
		if err != nil {
			return RepoSyncResult{}, err
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}

	factsPath := RepoFactsPath(proj.Root)
	tmp := factsPath + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return RepoSyncResult{}, fmt.Errorf("write temp repo facts: %w", err)
	}
	if err := os.Rename(tmp, factsPath); err != nil {
		_ = os.Remove(tmp)
		return RepoSyncResult{}, fmt.Errorf("commit repo facts: %w", err)
	}
	hash := HashBytes(buf.Bytes())
	_ = s.SetFileHash(factsPath, hash)

	// Ensure notes.md exists and reflects active facts if not yet present or empty.
	notesPath := RepoNotesPath(proj.Root)
	existingRepoNotes, _ := ReadMarkdown(notesPath)
	if existingRepoNotes == "" {
		localNotes, _ := ReadMarkdown(ProjectNotesPath(s.homeDir, proj.Key))
		if localNotes != "" {
			_, _, _ = s.WriteProjectNotes(proj, localNotes, projectMaxLines)
		} else {
			active, _ := s.ListFacts(ScopeProject, proj.Key, StatusActive, projectMaxLines)
			if len(active) > 0 {
				body := RenderDeterministicNotes("Project Notes: "+proj.Name, active, projectMaxLines)
				_, _, _ = s.WriteProjectNotes(proj, body, projectMaxLines)
			} else {
				_, _, _ = s.WriteProjectNotes(proj, "# Project Notes: "+proj.Name+"\n", projectMaxLines)
			}
		}
	}

	return RepoSyncResult{
		Mode:          "repo",
		RepoDir:       repoDir,
		NotesPath:     notesPath,
		FactsPath:     factsPath,
		SHA256:        hash,
		ExportedFacts: len(facts),
	}, nil
}

// SyncRepoBidirectional pulls any new git-synced changes first, then exports local additions back to .pro-memory/.
func (s *Store) SyncRepoBidirectional(proj project.Identity, projectMaxLines int) (RepoSyncResult, error) {
	if !IsRepoSynced(proj) {
		return RepoSyncResult{Mode: "local", NotesPath: ProjectNotesPath(s.homeDir, proj.Key)}, nil
	}
	pulled, err := s.PullRepoIntoStore(proj)
	if err != nil {
		return pulled, err
	}
	exported, err := s.ExportProjectToRepo(proj, projectMaxLines)
	if err != nil {
		return pulled, err
	}
	exported.ImportedFacts = pulled.ImportedFacts
	exported.Changed = pulled.Changed
	return exported, nil
}

func HashBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func ShortHash(text string) string {
	if text == "" {
		return ""
	}
	h := HashBytes([]byte(text))
	if len(h) > 8 {
		return h[:8]
	}
	return h
}
