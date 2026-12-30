package historysource

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/google/uuid"
)

// A transcript controls its session ID. Only one non-option ASCII argument
// can ever enter a command or a URI. Do not interpolate CWD or client settings.
func resumeID(id string) bool {
	if len(id) < 1 || len(id) > 200 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || i > 0 && (c == '_' || c == '-' || c == '.') {
			continue
		}
		return false
	}
	return true
}

// Database adapters namespace IDs by the relative profile directory.
// Only undo that prefix when it can be verified against this exact origin.
func nativeResumeID(host, id, rel string) string {
	switch host {
	case "hermes", "opencode", "kilo", "mimo", "devin", "copilot":
		if dir := filepath.Dir(rel); dir != "." && strings.HasSuffix(strings.ToLower(rel), ".db") {
			if runtime.GOOS == "windows" {
				dir = strings.ToLower(dir)
			}
			sum := sha256.Sum256([]byte(dir))
			raw, ok := strings.CutPrefix(id, hex.EncodeToString(sum[:8])+":")
			if !ok {
				return ""
			}
			return raw
		}
	}
	return id
}

func resumeAction(host, session, root, rel string) (string, string) {
	id := nativeResumeID(host, session, rel)
	if !resumeID(id) {
		return "", ""
	}
	file := strings.ToLower(filepath.Base(rel))
	switch host {
	case "codex":
		link := ""
		// The desktop handler cannot target a custom CODEX_HOME.
		if home, err := os.UserHomeDir(); err == nil && os.Getenv("CODEX_HOME") == "" && strings.HasSuffix(file, ".jsonl") {
			sessions := filepath.Join(home, ".codex", "sessions")
			under, err := filepath.Rel(sessions, filepath.Join(root, rel))
			if err == nil && filepath.IsLocal(under) && CurrentProfile(host, root) && len(id) == 36 && uuid.Validate(id) == nil {
				link = "codex://threads/" + id
			}
		}
		return "codex resume " + id, link
	case "claude":
		return "claude --resume " + id, ""
	case "factory":
		return "droid --resume " + id, ""
	case "cursor":
		if file != "state.vscdb" {
			return "cursor-agent --resume " + id, ""
		}
	case "opencode":
		if file == "opencode.db" {
			return "opencode --session " + id, ""
		}
		if file == "opencode-next.db" {
			return "opencode2 --session " + id, ""
		}
	case "kilo":
		if file == "kilo.db" {
			return "kilo --session " + id, ""
		}
	case "copilot":
		return "copilot --resume=" + id, ""
	case "hermes":
		profile := "default"
		dir := filepath.Dir(filepath.Join(root, rel))
		if strings.EqualFold(filepath.Base(filepath.Dir(dir)), "profiles") {
			profile = filepath.Base(dir)
			if !resumeID(profile) {
				return "", ""
			}
		}
		return "hermes --profile " + profile + " --resume " + id, ""
	case "antigravity":
		return "agy --conversation=" + id, ""
	case "kiro":
		return "kiro-cli chat --resume-id " + id, ""
	case "qoder", "codebuddy", "devin", "grok", "omp":
		return host + " --resume " + id, ""
	case "kimi", "pi", "mimo":
		return host + " --session " + id, ""
	}
	return "", ""
}

// BackupLink is reserved for an explicit, warned manual copy in the desktop
// workbench. Other callers receive no link to a potentially unrelated thread.
func BackupLink(a HistoryActions) string { return a.backupLink }

// RequiresProfileSwitch includes profiles nested inside a single source grant.
func RequiresProfileSwitch(a HistoryActions) bool { return a.alternateProfile }

func (a *HistoryActions) describeResume(dir *os.Root, rel string, info os.FileInfo, grant, host, session string) {
	if host == "antigravity" && strings.Contains(session, "#") {
		// Desktop, IDE and CLI can have the same native ID but different
		// conversations. Removing the index suffix loses that distinction.
		a.SourceStatus = "原始文件可用，多个 Antigravity 客户端可能共用此编号，无法唯一定位续聊目标"
		return
	}
	if host == "alma" {
		if !resumeID(session) {
			a.SourceStatus = "无法确认 Alma 会话编号，已停用续聊链接"
			return
		}
		link := "alma://thread/" + session
		switch {
		case !SamePath(rel, "chat_threads.db"):
			a.SourceStatus = "此会话来自 Alma 备份，无法确认当前账号中仍有原会话"
			if ext := strings.ToLower(filepath.Ext(rel)); ext == ".zip" || ext == ".json" {
				a.backupLink = link
			}
		case grant != host || !CurrentProfile(host, a.root):
			a.SourceStatus = "此会话来自其他 Alma 账号或配置目录，无法确认默认客户端的续聊目标"
		case !sqliteHeader(dir, rel, info):
			a.SourceStatus = "无法确认 Alma 原始数据库，已停用续聊链接"
		default:
			a.ResumeLink = link
		}
		return
	}
	a.ResumeCommand, a.ResumeLink = resumeAction(host, session, a.root, rel)
	if a.ResumeCommand == "" {
		return
	}
	a.alternateProfile = grant != host || !CurrentProfile(host, a.root)
	// These clients cannot select a nested database from the command.
	// Hermes is different: its validated --profile argument names the profile.
	switch host {
	case "opencode", "kilo", "copilot", "mimo", "devin":
		a.alternateProfile = a.alternateProfile || filepath.Dir(rel) != "."
	}
	if a.alternateProfile {
		a.ResumeLink = ""
		a.SourceStatus += "，请切换到原账号或原配置目录后再执行续聊命令"
	}
}

func sqliteHeader(dir *os.Root, rel string, info os.FileInfo) bool {
	file, err := openCheckedFile(dir, rel, info)
	if err != nil {
		return false
	}
	defer file.Close()
	var header [16]byte
	_, err = io.ReadFull(file, header[:])
	return err == nil && string(header[:]) == "SQLite format 3\x00"
}
