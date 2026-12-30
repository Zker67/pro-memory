package nativememory

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"unicode/utf8"
)

// The upstream MemoryStore (1f4b0798) counts Unicode characters in the
// normalized delimiter-joined records. A file grant does not authorize
// reading the profile's configuration, so use the published defaults.
func checkHermesEdit(name, raw, next string, in EditInput) error {
	limit := 2200
	if strings.EqualFold(name, "USER.md") {
		limit = 1375
	}
	before := hermesEntries(raw)
	after := hermesEntries(next)
	if utf8.RuneCountInString(strings.Join(after, "\n§\n")) > limit {
		return fmt.Errorf("超出 Hermes 默认记忆容量（%d 个字符，含记录分隔符）", limit)
	}
	if in.Action == "restore" {
		return nil
	}
	invalid := errors.New("Hermes 每次只能编辑一条记录，不能跨越或插入独占一行的 § 分隔符")
	for _, part := range []string{in.Text, in.Old} {
		for line := range strings.SplitSeq(part, "\n") {
			if strings.TrimSpace(line) == "§" {
				return invalid
			}
		}
	}
	if in.Action == "append" {
		if len(after) != len(before)+1 || !slices.Equal(before, after[:len(before)]) || after[len(before)] != strings.TrimSpace(strings.ReplaceAll(in.Text, "\r\n", "\n")) {
			return invalid
		}
	} else if len(before) != len(after) {
		return invalid
	}
	seen := map[string]bool{}
	for _, entry := range after {
		if seen[entry] {
			return errors.New("Hermes 记录重复，请先核对已有记忆")
		}
		seen[entry] = true
	}
	return nil
}

func hermesEntries(raw string) []string {
	var entries []string
	for part := range strings.SplitSeq(strings.ReplaceAll(raw, "\r\n", "\n"), "\n§\n") {
		if text := strings.TrimSpace(part); text != "" {
			entries = append(entries, text)
		}
	}
	return entries
}

// Cooperate with the client's existing sidecar without creating a new
// permanent file outside the approved document.
func lockHermes(root *os.Root, name string) (*os.File, error) {
	name += ".lock"
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || linked(info) || !info.Mode().IsRegular() {
		return nil, errEdit
	}
	f, err := lockEdit(root, name)
	if err != nil {
		return nil, errEdit
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || !singleLink(f) {
		f.Close()
		return nil, errEdit
	}
	return f, nil
}
