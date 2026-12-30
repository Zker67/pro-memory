package native

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func (s *scanner) beginKiroBatch(root string) func() {
	original := s.ctx
	s.ctx = context.WithValue(original, kiroBatchKey{}, &kiroBatch{root: root, scan: s})
	return func() { s.ctx = original }
}

// Route a sidecar to its sibling transcript. No path supplied by an event
// inside the transcript is used to discover a file.
func kiroTarget(path string) string {
	name := strings.ToLower(filepath.Base(path))
	if name == "session.json" {
		main := filepath.Join(filepath.Dir(path), "messages.jsonl")
		if matchKiroV3("kiro", main) {
			return main
		}
	}
	if filepath.Ext(name) == ".json" {
		log := strings.TrimSuffix(path, filepath.Ext(path)) + ".jsonl"
		if matchKiroV2(log) {
			return log
		}
		return ""
	}
	if matchKiroV2(path) || matchKiroV3("kiro", path) {
		return path
	}
	return ""
}

func (s *scanner) kiroNotifications(root string, paths []string) error {
	scope := directories("kiro", root)[0]
	targets := make(map[string]string)
	var order []string
	for _, path := range paths {
		if !within(scope, path) {
			continue
		}
		path = kiroTarget(filepath.Clean(path))
		if path == "" || !within(scope, path) {
			continue
		}
		name := canonical(path)
		if _, ok := targets[name]; !ok {
			order = append(order, name)
		}
		targets[name] = path
	}
	if len(order) == 0 {
		return nil
	}
	if !Granted(s.st.HomeDir(), s.cfg, "kiro", root) {
		return errGrant
	}
	// messages.jsonl precedes sub-executions. Coalesce repeated parent and
	// sidecar events without losing independently notified child changes.
	sort.Strings(order)
	for _, name := range order {
		if err := s.ctx.Err(); err != nil {
			return err
		}
		path := targets[name]
		src, ok := kiroV3Location(path)
		if !ok || src.owner != "" {
			if err := s.file("kiro", root, path, true); err != nil {
				return err
			}
			continue
		}
		previous, err := s.st.NativeProgress(s.ctx, key("kiro", canonical(root), name))
		if err != nil {
			return err
		}
		if err := s.file("kiro", root, path, true); err != nil {
			return err
		}
		batch := kiroBatchFor(s.ctx, root)
		var old map[string]string
		if !previous.Failed && batch.path == path && batch.index != nil {
			if batch.err != nil {
				continue
			}
			if json.Unmarshal([]byte(previous.State), &old) != nil || old["workspace"] != batch.index.digests["workspace"] {
				old = nil
			}
			if old != nil && maps.Equal(old, batch.index.digests) {
				continue
			}
		}
		dir := filepath.Join(src.dir, "sub-executions")
		if !within(scope, dir) {
			continue
		}
		info, err := os.Lstat(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !info.IsDir() || !realPath(dir) {
			s.report.Errors++
			continue
		}
		files, err := os.ReadDir(dir)
		if err != nil {
			s.report.Errors++
			continue
		}
		for _, file := range files {
			if err := s.ctx.Err(); err != nil {
				return err
			}
			if !file.Type().IsRegular() {
				continue
			}
			path := filepath.Join(dir, file.Name())
			child, ok := kiroV3Location(path)
			if !ok || child.owner == "" {
				continue
			}
			if _, direct := targets[canonical(path)]; direct {
				continue
			}
			if old != nil {
				id := key(child.session)
				if old[id] == batch.index.digests[id] {
					continue
				}
			}
			if err := s.file("kiro", root, path, false); err != nil {
				return err
			}
		}
	}
	return nil
}
