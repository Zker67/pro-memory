package nativememory

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

// Home confines discovery to a supplied profile, ignoring all host overrides.
// History roots are hints only. AutoOnly skips unbound project data.
// ProjectOnly omits personal locations when iterating registered projects.
type DiscoveryInput struct {
	Agent, Home, ProjectRoot string
	AutoOnly, ProjectOnly    bool
	// LocationsOnly proves each directory has a readable entry, without
	// counting every file. Detailed discovery keeps exact counts.
	LocationsOnly bool
	// ProjectBindings maps exact client folders to a unique history owner.
	// An empty owner explicitly blocks fallback to a client registry.
	ProjectBindings map[string]string
	Roots           map[string]string
	ExtraRoots      map[string][]string
}

type DiscoveryPage struct {
	Items   []Candidate `json:"items"`
	Skipped int         `json:"skipped,omitempty"`
}

// Path is local to the confirmation UI. Never serialize account paths to agents.
type Candidate struct {
	Agent       string `json:"agent"`
	Path        string `json:"-"`
	Kind        string `json:"kind"`
	Label       string `json:"label"`
	ProjectOnly bool   `json:"project_only"`
	ManualOnly  bool   `json:"manual_only,omitempty"`
	Count       int    `json:"count"`
}

type discovery struct {
	ctx         context.Context
	probe       discoveryProbe
	page        DiscoveryPage
	agent       string
	project     string
	in          DiscoveryInput
	local       bool
	useEnv      bool
	seen, tried map[string]bool
}

func Discover(ctx context.Context, in DiscoveryInput) (DiscoveryPage, error) {
	return discover(ctx, in, 128)
}

func discover(ctx context.Context, in DiscoveryInput, parentLimit int) (DiscoveryPage, error) {
	in.Agent = strings.ToLower(strings.TrimSpace(in.Agent))
	if in.Agent != "" && !knownAgent(in.Agent) {
		return DiscoveryPage{}, errGrant
	}
	if in.ProjectOnly {
		in.AutoOnly = true
	}
	useEnv := in.Home == ""
	if useEnv {
		home, err := os.UserHomeDir()
		if err != nil {
			return DiscoveryPage{}, errGrant
		}
		in.Home = home
	}
	if !safeBase(in.Home) || in.ProjectRoot != "" && !safeBase(in.ProjectRoot) {
		return DiscoveryPage{}, errGrant
	}
	d := discovery{ctx: ctx, in: in, useEnv: useEnv, page: DiscoveryPage{Items: []Candidate{}}, seen: map[string]bool{}, tried: map[string]bool{}}
	d.probe.limit = parentLimit
	defer d.probe.close()
	if in.ProjectRoot != "" {
		if st, err := localStat(in.ProjectRoot); err == nil && st.IsDir() {
			d.project = filepath.Clean(in.ProjectRoot)
		}
	}
	for _, agent := range agents {
		if err := ctx.Err(); err != nil {
			return DiscoveryPage{}, err
		}
		if in.Agent != "" && agent != in.Agent {
			continue
		}
		d.agent = agent
		d.locations(in, useEnv)
	}
	if err := ctx.Err(); err != nil {
		return DiscoveryPage{}, err
	}
	return d.page, nil
}

func safeBase(p string) bool {
	return len(p) <= 4096 && utf8.ValidString(p) && filepath.IsAbs(p) && filepath.Dir(filepath.Clean(p)) != filepath.Clean(p) &&
		!strings.HasPrefix(filepath.ToSlash(p), "//") && !strings.Contains(p[len(filepath.VolumeName(p)):], ":") && safeName(p)
}

func uniqueFile(root *os.Root, name string, info os.FileInfo) bool {
	f, err := root.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	actual, err := f.Stat()
	return err == nil && os.SameFile(actual, info) && singleLink(f)
}

// Check the same file and directory constraints as the reader. Do not call
// Validate here: it verifies SQLite schemas, which requires opening the DB.
func (d *discovery) add(path, caption string, project bool) {
	d.candidate(path, caption, project, project && !d.local)
}

func (d *discovery) candidate(path, caption string, project, manual bool) {
	if d.in.ProjectOnly && !project || d.in.AutoOnly && manual || d.ctx.Err() != nil || !safeBase(path) {
		return
	}
	path = filepath.Clean(path)
	key := (Grant{}).localKey(path, "")
	if d.tried[d.agent+key] {
		return
	}
	d.tried[d.agent+key] = true
	info, err := d.probe.stat(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			d.page.Skipped++
		}
		return
	}
	g := Grant{ID: "discovery", Agent: d.agent, Path: path}
	// Inventory may use an isolated fixture home. The real user scope for
	// Claude subagents is checked again on authorization and every read.
	if project || d.agent == "claude" && strings.EqualFold(filepath.Base(filepath.Dir(path)), "agent-memory") {
		g.ProjectKey = "candidate"
	}
	if _, err = validatePath(g); err != nil {
		d.page.Skipped++
		return
	}
	c := Candidate{Agent: d.agent, Path: path, Label: caption, ProjectOnly: project, ManualOnly: manual, Count: 1}
	if info.IsDir() {
		if directoryKind(g, path) == "" {
			return
		}
		s := selection{firstOnly: d.in.LocationsOnly}
		if err := s.inventory(d.ctx, g, true); err != nil {
			d.page.Skipped++
			return
		}
		d.page.Skipped += s.skipped
		c.Count = len(s.items)
		if c.Count == 0 {
			return
		}
		c.Kind = s.items[0].Kind
		for _, item := range s.items {
			if item.Kind == "memory" {
				c.Kind = "memory"
				break
			}
			if item.Kind == "summary" {
				c.Kind = "summary"
			}
		}
	} else {
		c.Kind = fileKind(g, path)
		if c.Kind == "database" {
			c.Kind = "memory"
		}
	}
	// Shared instruction files may be understood by several clients. The
	// unfiltered overview shows them once. Never suppress a separate memory
	// store merely because another client can also consume that path.
	if c.Kind == "instruction" {
		if d.seen[key] && !(d.in.AutoOnly && sharedInstructionAlias(c)) {
			return
		}
		d.seen[key] = true
	}
	d.page.Items = append(d.page.Items, c)
}

// Enumerate only one level of a named client container. A child is never
// itself scanned for arbitrary documents, only for the agreed relative path.
func (d *discovery) children(base string, visit func(string)) {
	if d.ctx.Err() != nil || !safeBase(base) {
		return
	}
	info, err := d.probe.stat(base)
	if err != nil || !info.IsDir() {
		if !errors.Is(err, os.ErrNotExist) {
			d.page.Skipped++
		}
		return
	}
	if d.probe.limit > 0 {
		verified, err := localStat(base)
		if err != nil || !os.SameFile(info, verified) {
			d.page.Skipped++
			return
		}
	}
	f, err := os.Open(base)
	if err != nil {
		d.page.Skipped++
		return
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		d.page.Skipped++
		return
	}
	entries, err := f.ReadDir(maxEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		d.page.Skipped++
		return
	}
	if len(entries) > maxEntries {
		d.page.Skipped++
		return
	}
	var dirs []string
	for _, e := range entries {
		if e.IsDir() && safeName(e.Name()) && filepath.IsLocal(e.Name()) && !strings.HasPrefix(e.Name(), ".") {
			dirs = append(dirs, filepath.Join(base, e.Name()))
		}
	}
	slices.Sort(dirs)
	for _, dir := range dirs {
		if d.ctx.Err() != nil {
			return
		}
		visit(dir)
	}
}

// Aliases are preserved for per-client navigation, while generic project
// files like AGENTS.md should not create a source for every client.
func sharedInstructionAlias(c Candidate) bool {
	switch c.Agent {
	case "cursor", "cursor_ide", "workbuddy", "codebuddy":
		return true
	case "gemini", "antigravity":
		return strings.EqualFold(filepath.Base(c.Path), "gemini.md")
	}
	return false
}
