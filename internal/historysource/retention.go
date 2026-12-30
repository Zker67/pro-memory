package historysource

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	claudeDay           = 24 * time.Hour
	claudeDefaultDays   = 30
	claudeWarningWindow = 7 * claudeDay
)

// Only the selected, stable main transcript reaches this point. Derive the
// config location from the grant-relative path, never from the user's home.
func claudeRetention(root *os.Root, rel string, info os.FileInfo, now time.Time) string {
	if !filepath.IsLocal(rel) || filepath.Clean(rel) != rel || !SafeName(rel) ||
		!strings.EqualFold(filepath.Ext(rel), ".jsonl") || info.Size() == 0 || filepath.Dir(rel) == "." {
		return ""
	}
	projects := filepath.Dir(filepath.Dir(rel))
	policy := claudeCleanupPolicy{days: claudeDefaultDays}
	switch {
	case projects == "." && SamePath(filepath.Base(root.Name()), "projects"):
		// The parent settings file is outside this grant. Do not even stat it.
	case SamePath(filepath.Base(projects), "projects"):
		var valid bool
		policy, valid = claudePolicyAt(root, filepath.Dir(projects))
		if !valid {
			return ""
		}
	default:
		return ""
	}

	days := policy.days
	if !claudeDueSoon(info.ModTime(), days, now) {
		return ""
	}
	if policy.desktopDays != days {
		file, err := openCheckedFile(root, rel, info)
		if err != nil {
			return ""
		}
		desktop, known := claudeDesktop(file, info.Size())
		file.Close()
		if !known {
			return ""
		}
		if desktop {
			days = policy.desktopDays
			if !claudeDueSoon(info.ModTime(), days, now) {
				return ""
			}
		}
	}

	due := info.ModTime().Add(time.Duration(days) * claudeDay)
	when := "最早于 " + due.Format(time.DateOnly) + " 清理"
	if !due.After(now) {
		when = "已于 " + due.Format(time.DateOnly) + " 到期，下次清理时可能被删除"
	}
	basis := "按默认 30 天估算，实际期限以客户端设置为准"
	if policy.managed || days != policy.days && policy.desktopManaged {
		basis = fmt.Sprintf("按托管设置的 %d 天估算", days)
	} else if policy.configured || days != policy.days {
		basis = fmt.Sprintf("按此账号设置的 %d 天估算", days)
	}
	return "Claude Code 原文件" + when + "（" + basis + "）。"
}

func claudeDueSoon(modified time.Time, days int64, now time.Time) bool {
	// A very large configured duration must never wrap into the past.
	return days > 0 && days <= int64(now.Add(claudeWarningWindow).Sub(modified)/claudeDay)
}

// Only the opening and most recent entrypoints matter. Reading at most
// 384 KiB keeps a very long tool response from blocking the reader.
func claudeDesktop(file io.ReaderAt, size int64) (desktop, known bool) {
	const head, tail = 128 << 10, 256 << 10
	regions := [][2]int64{{0, size}}
	if size > head+tail {
		regions = [][2]int64{{0, head}, {size - tail, size}}
	}
	var first, last string
	for _, region := range regions {
		data := make([]byte, region[1]-region[0])
		if _, err := file.ReadAt(data, region[0]); err != nil {
			return false, false
		}
		if region[0] > 0 {
			_, data, _ = bytes.Cut(data, []byte{'\n'})
		}
		if region[1] < size {
			n := bytes.LastIndexByte(data, '\n')
			if n < 0 {
				continue
			}
			data = data[:n]
		}
		var ok bool
		if region[0] == 0 {
			first, ok = claudeEntrypoint(data, false)
			if !ok {
				return false, false
			}
			if desktopEntrypoint(first) {
				return true, true
			}
		}
		if region[1] == size {
			last, ok = claudeEntrypoint(data, true)
			if !ok {
				return false, false
			}
		}
	}
	if desktopEntrypoint(last) {
		return true, true
	}
	return false, len(regions) == 1 || first != "" && last != ""
}

// Walk inward from each end so large sessions normally decode only two rows.
func claudeEntrypoint(data []byte, fromEnd bool) (string, bool) {
	for len(data) > 0 {
		var line []byte
		if fromEnd {
			n := bytes.LastIndexByte(data, '\n')
			line, data = data[n+1:], data[:max(n, 0)]
		} else {
			line, data, _ = bytes.Cut(data, []byte{'\n'})
		}
		if !bytes.Contains(line, []byte(`"entrypoint"`)) {
			continue
		}
		var row struct {
			Entrypoint string `json:"entrypoint"`
		}
		if json.Unmarshal(line, &row) != nil {
			return "", false
		}
		if row.Entrypoint != "" {
			return row.Entrypoint, true
		}
	}
	return "", true
}

func desktopEntrypoint(entry string) bool {
	switch strings.ToLower(entry) {
	case "claude-desktop", "claude-desktop-3p", "local-agent", "local_agent":
		return true
	}
	return false
}
