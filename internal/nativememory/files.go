package nativememory

import (
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Zker67/pro-memory/internal/redact"
)

var label = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

// Validate accepts a single local source, never a profile, workspace or a
// sessions directory from which additional memory locations could be guessed.
func Validate(g Grant) (Grant, error) {
	g, err := validatePath(g)
	if err != nil {
		return Grant{}, err
	}
	// A generic directory needs at least one visible directly selectable
	// document. An empty client profile must not become a future grant.
	if st, err := localStat(g.Path); err != nil {
		return Grant{}, errGrant
	} else if st.IsDir() {
		var check selection
		if err := check.files(context.Background(), g); err != nil {
			return Grant{}, errGrant
		}
		if sourceKind(g, g.Path) == "document" && len(check.items) == 0 {
			return Grant{}, errGrant
		}
	}
	if grokTopicFile(g, g.Path) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := grokTopicVisible(ctx, g.Path); err != nil {
			return Grant{}, errGrant
		}
	}
	if fileKind(g, g.Path) == "database" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := withMemoryDB(ctx, g, nil); err != nil {
			return Grant{}, errSource
		}
	}
	return g, nil
}

func validatePath(g Grant) (Grant, error) {
	g.Agent = strings.ToLower(strings.TrimSpace(g.Agent))
	if !knownAgent(g.Agent) || !label.MatchString(g.ID) || g.ProjectKey != "" && (!label.MatchString(g.ProjectKey) ||
		g.ProjectKey == "global" || redact.ContainsSecret(g.ProjectKey)) {
		return Grant{}, errGrant
	}
	p := filepath.FromSlash(g.Path)
	if len(p) > 4096 || !utf8.ValidString(p) || !filepath.IsAbs(p) || strings.HasPrefix(filepath.ToSlash(p), "//") ||
		strings.ContainsAny(p[len(filepath.VolumeName(p)):], ":") || !safeName(p) {
		return Grant{}, errGrant
	}
	g.Path = filepath.Clean(p)
	info, err := localStat(g.Path)
	if err != nil {
		return Grant{}, errGrant
	}
	if info.IsDir() {
		if sourceKind(g, g.Path) == "" || !safeDirectory(g, g.Path) {
			return Grant{}, errGrant
		}
		return g, nil
	}
	kind := fileKind(g, g.Path)
	if kind == "" || !info.Mode().IsRegular() {
		return Grant{}, errGrant
	}
	if kind == "database" {
		if g.Writable {
			return Grant{}, errGrant
		}
		if err := checkDatabase(g.Path); err != nil {
			return Grant{}, err
		}
	} else {
		if info.Size() > maxDocument {
			return Grant{}, errLarge
		}
		f, err := os.Open(g.Path)
		if err != nil {
			return Grant{}, errGrant
		}
		defer f.Close()
		opened, err := f.Stat()
		if err != nil || !os.SameFile(opened, info) || !singleLink(f) {
			return Grant{}, errGrant
		}
	}
	return g, nil
}

func safeName(path string) bool {
	if strings.ContainsFunc(path, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) {
		return false
	}
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		if deniedComponent(strings.ToLower(part)) {
			return false
		}
		if runtime.GOOS == "windows" && part != "." && strings.TrimRight(part, " .") != part {
			return false
		}
	}
	return true
}

// Reject links at every level before opening the requested directory. In
// particular, do not resolve a link into a network share to test its target.
func localStat(path string) (os.FileInfo, error) {
	volume := filepath.VolumeName(path)
	current := volume + string(filepath.Separator)
	var info os.FileInfo
	for _, part := range strings.Split(path[len(volume):], string(filepath.Separator)) {
		if part == "" {
			continue
		}
		current = filepath.Join(current, part)
		var err error
		info, err = os.Lstat(current)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() && !info.Mode().IsRegular() || linked(info) {
			return nil, errGrant
		}
	}
	if info == nil {
		return nil, errGrant
	}
	return info, nil
}

func (s *selection) files(ctx context.Context, g Grant) error {
	return s.inventory(ctx, g, false)
}

func (s *selection) inventory(ctx context.Context, g Grant, discovery bool) error {
	info, err := localStat(g.Path)
	if err != nil {
		return err
	}
	dir := g.Path
	if !info.IsDir() {
		dir = filepath.Dir(dir)
	} else if !safeDirectory(g, dir) || sourceKind(g, dir) == "" {
		// The selected file may have been replaced since validatePath.
		return errGrant
	}
	before, err := localStat(dir)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(before, opened) {
		return errGrant
	}
	if !info.IsDir() {
		if s.scanOffset > 0 {
			return nil
		}
		if grokTopicFile(g, g.Path) {
			if err := grokTopicVisible(ctx, g.Path); err != nil {
				return errGrant
			}
		}
		return s.file(ctx, g, root, filepath.Base(g.Path), fileKind(g, g.Path), info)
	}
	folder, err := root.Open(".")
	if err != nil {
		return err
	}
	defer folder.Close()
	entries, err := folder.ReadDir(maxEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if len(entries) > maxEntries {
		return errLarge
	}
	// Codex can version its built-in store in place. Even with explicit
	// authorization of that directory, never export arbitrary repository
	// documents or nested rollout summaries through this exception.
	codexStore := false
	for _, entry := range entries {
		if g.Agent == "codex" && strings.EqualFold(filepath.Base(dir), "memories") &&
			strings.EqualFold(filepath.Base(filepath.Dir(dir)), ".codex") && strings.EqualFold(entry.Name(), ".git") {
			codexStore = true
			continue
		}
		if projectMarker(entry.Name()) {
			return errGrant
		}
	}
	// The continuation counts eligible documents, independent of the
	// paginated matches. Filesystem enumeration order is not stable.
	slices.SortFunc(entries, func(a, b os.DirEntry) int { return cmp.Compare(a.Name(), b.Name()) })
	kind := sourceKind(g, dir)
	// Gemini's legacy context and MiMo's lower-case index are fallbacks.
	// Prefer the active index in a directory without hiding a direct grant.
	fallback := ""
	if g.Agent == "gemini" && kind == "memory" || kind == "mimo" {
		for _, e := range entries {
			if e.Name() == "MEMORY.md" && e.Type().IsRegular() {
				fallback = "memory.md"
				if g.Agent == "gemini" {
					fallback = "GEMINI.md"
				}
				break
			}
		}
	}
	ordinal := 0
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := entry.Name()
		if name == fallback {
			continue
		}
		if codexStore {
			switch strings.ToLower(name) {
			case "memory.md", "raw_memories.md", "memory_summary.md":
			default:
				continue
			}
		}
		fileType := childKind(g, kind, name)
		if fileType == "" || !safeName(name) || !filepath.IsLocal(name) || entry.IsDir() {
			continue
		}
		// A reference already binds this exact filename to the client, source
		// and project. Keep all file checks for the match, skip unrelated I/O.
		if s.ref != "" && g.reference(name) != s.ref {
			continue
		}
		var child os.FileInfo
		// On Windows ReadDir already returned the no-follow metadata (including
		// reparse attributes) from this verified directory handle. A plain
		// listing never opens bodies. Don't issue a second syscall per row.
		// Discovery, searching and reading still use the root-relative probe,
		// and each new request starts with a new directory enumeration.
		if runtime.GOOS == "windows" && !discovery && s.ref == "" && s.term == "" {
			child, err = entry.Info()
		} else {
			child, err = root.Lstat(name)
		}
		if err != nil {
			if s.ref != "" {
				return err
			}
			s.skipped++
			continue
		}
		if !child.Mode().IsRegular() || linked(child) {
			continue
		}
		ordinal++
		if ordinal <= s.scanOffset {
			continue
		}
		if s.nextScanOffset > 0 || (s.term != "" && child.Size() <= maxDocument && child.Size() > int64(maxSearch-s.scanned)) {
			if s.nextScanOffset == 0 {
				s.nextScanOffset = ordinal - 1
			}
			s.skipped++
			continue
		}
		if discovery {
			// Only the kind and count leave discovery. Avoid
			// constructing references and titles for potentially private names.
			if child.Size() > maxDocument || !uniqueFile(root, name, child) {
				s.skipped++
			} else {
				s.items = append(s.items, Item{Kind: fileType})
				if s.firstOnly {
					return nil
				}
			}
			continue
		}
		if err := s.file(ctx, g, root, name, fileType, child); err != nil {
			if s.ref != "" {
				return err
			}
			s.skipped++
		}
	}
	return nil
}

func (s *selection) file(ctx context.Context, g Grant, root *os.Root, name, kind string, info os.FileInfo) error {
	if kind == "" || kind == "database" {
		return errGrant
	}
	item := g.item(name, kind, name, info.ModTime().Unix())
	item.dedupe = g.localKey(filepath.Join(root.Name(), name), "")
	if info.Size() > maxDocument {
		if item.Ref == s.ref {
			return errLarge
		}
		s.skipped++
		return nil
	}
	return s.consider(item, info.Size(), func() (string, error) {
		file, err := root.Open(name)
		if err != nil {
			return "", err
		}
		defer file.Close()
		same := func(now os.FileInfo, err error) bool {
			return err == nil && !linked(now) && os.SameFile(info, now) && now.Size() == info.Size() && now.ModTime().Equal(info.ModTime())
		}
		if !same(file.Stat()) || !singleLink(file) {
			return "", errGrant
		}
		// The size has passed both document and search budgets. Reserve
		// one extra byte so a growing file is still rejected at the boundary.
		data := make([]byte, info.Size()+1)
		n, err := io.ReadFull(file, data)
		if int64(n) != info.Size() || (err != io.ErrUnexpectedEOF && err != io.EOF) || !same(file.Stat()) || !same(root.Lstat(name)) {
			return "", errSource
		}
		data = data[:n]
		if grokTopicFile(g, g.Path) {
			if err := grokTopicMatches(ctx, g.Path, data); err != nil {
				return "", errGrant
			}
		}
		return string(data), nil
	})
}
