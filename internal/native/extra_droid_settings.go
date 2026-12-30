package native

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func droidSurface(source string) string {
	switch source {
	case "cli_tui":
		return "CLI"
	case "cli_exec":
		return "exec"
	case "cli_acp":
		return "ACP"
	case "desktop":
		return "Desktop"
	case "web":
		return "Web"
	case "ios":
		return "iOS"
	case "slack":
		return "Slack"
	case "jira":
		return "Jira"
	case "linear":
		return "Linear"
	case "microsoft-teams":
		return "Microsoft Teams"
	case "google-chat":
		return "Google Chat"
	case "imessage":
		return "iMessage"
	case "sessions_api", "api":
		return "API"
	case "sdk":
		return "SDK"
	case "automation", "readiness-remediation", "readiness-evaluation", "wiki-generation", "wiki-ci-setup":
		return "automation"
	}
	return ""
}

const droidSettingsSuffix = ".settings.json"

func droidSettingsPath(path string) bool {
	name := strings.ToLower(filepath.Base(path))
	return !strings.HasPrefix(name, ".") && strings.HasSuffix(name, droidSettingsSuffix)
}

func droidSettingsStamp(info os.FileInfo) string {
	return fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano())
}

// Droid rewrites this optional file independently of its transcript.
// A partial write or absent file must never erase known metadata.
func droidReadSettings(root, path string, meta *SessionMetadata) string {
	if !within(root, path) {
		return ""
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 4<<20 {
		return ""
	}
	f, size, err := openTranscriptSnapshot(root, path)
	if err != nil {
		return ""
	}
	defer f.Close()
	if size != info.Size() {
		return ""
	}
	raw, err := io.ReadAll(io.LimitReader(f, size))
	var settings struct {
		Model      string
		TokenUsage map[string]any
	}
	if err != nil || int64(len(raw)) != size || json.Unmarshal(raw, &settings) != nil {
		return ""
	}
	after, err := os.Lstat(path)
	if err != nil || !os.SameFile(info, after) || droidSettingsStamp(info) != droidSettingsStamp(after) {
		return ""
	}
	meta.Model = strings.TrimPrefix(transcriptMeta(map[string]any{"model": settings.Model}, "model"), "custom:")
	// thinkingTokens is included in outputTokens. inclusiveTokenUsage
	// also includes the worker sessions, each of which is indexed separately.
	meta.Tokens = metadataTokens(settings.TokenUsage, "inputTokens", "outputTokens", "cacheCreationTokens", "cacheReadTokens")
	return droidSettingsStamp(after)
}

// A settings-only event updates display fields against a previously verified
// checkpoint. It never schedules extraction or advances the transcript cursor.
func (s *scanner) refreshDroidSettings(root, path string, forced bool) error {
	if !within(root, path) || !sourceDirectory("factory", root, filepath.Dir(path)) {
		return nil
	}
	grant := canonical(root)
	marker := "droid_settings_" + key(grant, canonical(path))
	if s.seen[marker] {
		return nil
	}
	s.seen[marker] = true
	log := path[:len(path)-len(droidSettingsSuffix)] + ".jsonl"
	f, err := s.st.NativeProgress(s.ctx, key("factory", grant, canonical(log)))
	if err != nil {
		return err
	}
	if f.Failed || f.Stamp == "" || f.Stamp == "partial" {
		return nil
	}
	var state struct{ Session, SettingsStamp, CWD string }
	if json.Unmarshal([]byte(f.State), &state) != nil || state.Session == "" || s.cfg.FolderMode(state.CWD) == "off" {
		return nil
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	if !forced {
		current := droidSettingsStamp(info)
		if current == state.SettingsStamp {
			return nil
		}
		prior, err := s.st.GetWatermark(marker)
		if err != nil {
			return err
		}
		if prior == current {
			return nil
		}
	}
	if !Granted(s.st.HomeDir(), s.cfg, "factory", root) {
		return errGrant
	}
	logInfo, err := os.Lstat(log)
	if err != nil || !logInfo.Mode().IsRegular() || !realPath(log) {
		return nil
	}
	meta := SessionMetadata{Session: state.Session}
	tag := droidReadSettings(root, path, &meta)
	if tag == "" || meta.Model == "" && meta.Tokens == 0 {
		return nil
	}
	if !Granted(s.st.HomeDir(), s.cfg, "factory", root) {
		return errGrant
	}
	if err := s.st.SaveHistoryMetadata(s.ctx, "factory", root, []SessionMetadata{meta}); err != nil {
		return err
	}
	if _, ok := s.metadata.pending[state.Session]; ok {
		s.metadata.pending.merge(meta)
	}
	return s.st.SetWatermark(marker, tag)
}
