package historysource

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
)

type claudeCleanupPolicy struct {
	days, desktopDays   int64 // zero desktopDays means exempt
	configured, managed bool
	desktopManaged      bool
}

var errClaudeSettingsInvalid = errors.New("invalid Claude cleanup settings")

// Only these two keys survive parsing. No project, registry or system-wide
// settings are part of a Claude source grant.
type claudeSettings struct {
	cleanup, desktop json.RawMessage
}

func claudePolicyAt(root *os.Root, home string) (claudeCleanupPolicy, bool) {
	fallback := claudeCleanupPolicy{days: claudeDefaultDays}
	if !filepath.IsLocal(home) || filepath.Clean(home) != home || !SafeName(home) {
		return fallback, true
	}
	var user, remote claudeSettings
	budget := int64(1 << 20)
	for _, item := range []struct {
		file string
		out  *claudeSettings
	}{{"settings.json", &user}, {"remote-settings.json", &remote}} {
		if err := item.out.read(root, filepath.Join(home, item.file), &budget); err != nil {
			return fallback, !errors.Is(err, errClaudeSettingsInvalid)
		}
	}
	if err := remote.readFragments(root, filepath.Join(home, "remote-settings.d"), &budget); err != nil {
		return fallback, !errors.Is(err, errClaudeSettingsInvalid)
	}
	// Invalid values pause cleanup, including values shadowed by a policy.
	u, ok1 := claudeDays(user.cleanup, 1)
	d, ok2 := claudeDays(user.desktop, 0)
	m, ok3 := claudeDays(remote.cleanup, 1)
	md, ok4 := claudeDays(remote.desktop, 0)
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return claudeCleanupPolicy{}, false
	}
	if m != 0 {
		// Managed cleanup overrides both user retention and desktop exemption.
		return claudeCleanupPolicy{days: m, desktopDays: m, managed: true}, true
	}
	policy := fallback
	if u != 0 {
		policy.days, policy.configured = u, true
	}
	if remote.desktop != nil {
		d = md
		policy.desktopManaged = true
	}
	if d != 0 {
		policy.desktopDays = max(d, policy.days)
	}
	return policy, true
}

func claudeDays(raw json.RawMessage, minimum int64) (int64, bool) {
	if raw == nil {
		return 0, true
	}
	var days float64
	if bytes.Equal(raw, []byte("null")) || json.Unmarshal(raw, &days) != nil || days < float64(minimum) || days != math.Trunc(days) {
		return 0, false
	}
	if days >= math.MaxInt64 {
		return math.MaxInt64, true
	}
	return int64(days), true
}

func (settings *claudeSettings) read(root *os.Root, name string, budget *int64) error {
	info, err := sourceStat(root, name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Size() > *budget {
		return os.ErrInvalid
	}
	file, err := openCheckedFile(root, name, info)
	if err != nil {
		return err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, info.Size()+1))
	if err != nil || int64(len(data)) != info.Size() {
		return os.ErrInvalid
	}
	*budget -= info.Size()
	data = bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))
	if len(data) == 0 {
		return nil
	}
	var values map[string]json.RawMessage
	if json.Unmarshal(data, &values) != nil || values == nil {
		return errClaudeSettingsInvalid
	}
	if v := values["cleanupPeriodDays"]; v != nil {
		settings.cleanup = v
	}
	if v := values["desktopSessionCleanupPeriodDays"]; v != nil {
		settings.desktop = v
	}
	return nil
}

// Ordered remote policy fragments share the read budget with settings.json.
func (settings *claudeSettings) readFragments(root *os.Root, name string, budget *int64) error {
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return os.ErrInvalid
	}
	dir, err := openCheckedFile(root, name, info)
	if err != nil {
		return err
	}
	defer dir.Close()
	const limit = 32
	entries, err := dir.ReadDir(limit + 1)
	if len(entries) > limit || err != nil && err != io.EOF {
		return os.ErrInvalid
	}
	var files []string
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) == ".json" {
			files = append(files, entry.Name())
		}
	}
	slices.Sort(files)
	for _, file := range files {
		if err := settings.read(root, filepath.Join(name, file), budget); err != nil {
			return err
		}
	}
	return nil
}
