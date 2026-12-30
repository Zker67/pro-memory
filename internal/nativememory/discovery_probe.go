package nativememory

import (
	"os"
	"path/filepath"
)

// Probes live only for one discovery. Hold an already checked parent handle
// rather than trusting a cached positive Lstat followed by an absolute open:
// a parent may have become a junction since the first candidate was checked.
// Every match is validated again by absolute path before use.
type discoveryProbe struct {
	dirs          map[string]probeRoot
	limit, opened int
}
type probeRoot struct {
	root *os.Root
	err  error
}

func (p *discoveryProbe) close() {
	for _, entry := range p.dirs {
		if entry.root != nil {
			entry.root.Close()
		}
	}
	p.dirs = nil
	p.opened = 0
}

// A missing optional rule or profile needs no handle. Keep those negative
// results bounded separately so they don't exhaust the checked parent handles
// halfway through a multi-client inventory.
func (p *discoveryProbe) full() bool {
	return p.opened >= p.limit || len(p.dirs) >= 4*p.limit
}

func (p *discoveryProbe) stat(path string) (os.FileInfo, error) {
	if p.limit <= 0 {
		return localStat(path)
	}
	path = filepath.Clean(path)
	if hit, ok := p.dirs[path]; ok && hit.err != nil {
		return nil, hit.err
	}
	if p.dirs == nil {
		p.dirs = make(map[string]probeRoot)
	}
	dir := filepath.Dir(path)
	if _, ok := p.dirs[dir]; !ok && p.full() {
		// A profile can contain thousands of project folders. Don't retain a
		// corresponding number of handles or grow a scan without bound.
		return localStat(path)
	}
	parent := p.open(dir)
	if parent.err != nil {
		return nil, parent.err
	}
	if parent.root == nil {
		return localStat(path)
	}
	info, err := parent.root.Lstat(filepath.Base(path))
	if err != nil {
		if os.IsNotExist(err) && !p.full() {
			p.dirs[path] = probeRoot{err: err}
		}
		return nil, err
	}
	if linked(info) || (!info.IsDir() && !info.Mode().IsRegular()) {
		return nil, errGrant
	}
	return info, nil
}

func (p *discoveryProbe) open(dir string) probeRoot {
	if entry, ok := p.dirs[dir]; ok {
		return entry
	}
	var entry probeRoot
	if parent := filepath.Dir(dir); parent == dir {
		entry.root, entry.err = os.OpenRoot(dir)
	} else {
		ancestor := p.open(parent)
		if ancestor.err != nil || ancestor.root == nil {
			return ancestor
		}
		if p.full() {
			return probeRoot{}
		}
		name := filepath.Base(dir)
		st, err := ancestor.root.Lstat(name)
		switch {
		case err != nil:
			entry.err = err
		case !st.IsDir() || linked(st):
			entry.err = errGrant
		default:
			entry.root, entry.err = ancestor.root.OpenRoot(name)
			if entry.err == nil {
				opened, err := entry.root.Stat(".")
				if err != nil || !os.SameFile(st, opened) {
					entry.root.Close()
					entry = probeRoot{err: errGrant}
				}
			}
		}
	}
	if entry.root != nil {
		p.opened++
	}
	p.dirs[dir] = entry
	return entry
}
