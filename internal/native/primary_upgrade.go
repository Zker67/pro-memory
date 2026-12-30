package native

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Zker67/pro-memory/internal/config"
)

type primaryUpgrade struct {
	marker string
	probe  bool
	files  map[string]bool
}

// Only a full sweep may advance a grant's parser version. Notifications
// and partial scans leave the next opportunity to reconcile old turns.
func (s *scanner) preparePrimaryUpgrade(host, root string) error {
	if config.SourceBase(host) != "claude" && host != "codex" {
		return nil
	}
	marker := "native_user_v2_" + key(host, canonical(root))
	version, err := s.st.GetWatermark(marker)
	if err != nil {
		return err
	}
	// A short-lived preview recognized only the longer Codex request
	// heading. Recover those files without replaying all old sources.
	if host == "codex" && version == "ready" {
		s.upgrade.marker = marker
		s.upgrade.files, err = s.st.CodexRequestFiles(s.ctx, root)
		return err
	}
	// "ready" predates per-block project envelopes. Only Claude needs
	// this pass. Leave other and newer parser watermarks untouched.
	if version != "" && !(version == "ready" && config.SourceBase(host) == "claude") {
		return nil
	}
	s.upgrade.marker = marker
	if host == "codex" {
		s.upgrade.files, err = s.st.PrepareCodexUpgrade(s.ctx, root, codexReplayBody)
	} else {
		// Claude's trigger origin is an event field absent from the old store.
		s.upgrade.probe, err = s.st.HasSourceHistory(host, root)
	}
	return err
}

func (s *scanner) finishPrimaryUpgrade(host, root string) error {
	if s.upgrade.marker == "" {
		return nil
	}
	if s.upgrade.probe {
		if err := s.st.ClearProjectPlaceholder(s.ctx, host, root); err != nil {
			return err
		}
	}
	version := "project-blocks"
	if host == "codex" {
		version = "requests"
	}
	return s.st.SetWatermark(s.upgrade.marker, version)
}

// The scanner checks the live grant before calling this once for an old
// checkpoint. Probe only its already committed bytes. A match is a reason
// to run the normal parser, never evidence that a turn should be hidden.
func needsPrimaryReplay(ctx context.Context, host, root, path string, end int64) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	host = parserHost(host)
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) || !matchPrimary(host, path) || !realPath(root) || !realPath(path) {
		return false, errGrant
	}
	f, err := os.OpenInRoot(root, rel)
	if err != nil {
		return false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, errGrant
	}
	if end < 0 || end > info.Size() || strings.EqualFold(filepath.Ext(path), ".zst") {
		return true, nil
	}
	// Existing filters already removed leading AGENTS, environment, and
	// interruption tags. A leading image marker can have masked them.
	// An escaped ASCII code point could obscure any of these signatures.
	markers := []string{
		`\u00`, "[image]", "<skill>", "SKILL.md", "<relay from=", "<local-command-",
		"<bash-stdout", "<bash-stderr", "<recommended_plugins", "<workspace", "<context", "<session_context", "<system-",
		"# Files pasted by the user", "# Files mentioned by the user", "# Context from my IDE setup:",
		"## Referenced ChatGPT conversation", "IMPORTANT: Do NOT read", "Caveat: The messages below",
		"The following is the Codex agent history", "[Request interrupted by user",
	}
	if host == "codex" {
		markers = append(markers, "codex-acp", "Your current thread ID is: ", "System: You are running inside Alma")
	} else {
		markers = append(markers, "<wake reason=", `"turnOrigin"`, `"origin"`, "custom-title", "ai-title")
	}
	// Keep more than the longest marker at the previous block's tail.
	// Do not allocate a transcript-sized buffer for large single-line events.
	const block, overlap = 256 << 10, 128
	buf := make([]byte, min(end, block)+overlap)
	keep := 0
	for end > 0 {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		n, err := io.ReadFull(f, buf[keep:keep+int(min(end, block))])
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		data := buf[:keep+n]
		for _, marker := range markers {
			if bytes.Contains(data, []byte(marker)) {
				return true, ctx.Err()
			}
		}
		end -= int64(n)
		keep = min(len(data), overlap)
		copy(buf, data[len(data)-keep:])
	}
	return false, ctx.Err()
}

// Codex user blocks are already decoded and sanitized in the old store.
// Search those few words instead of scanning tool outputs, system prompts
// and attachments for markers which are only meaningful in user turns.
func codexReplayBody(body string) bool {
	if primaryUserBlock(body) != body || strings.Contains(body, "Your current thread ID is: ") || strings.Contains(body, "System: You are running inside Alma") {
		return true
	}
	// Old multi-block messages retained newlines but lost block boundaries.
	// A match only selects a transcript for the normal, block-aware parser.
	for _, marker := range []string{
		"\n<skill>", "\n<relay from=", "\n<local-command-",
		"\n<bash-stdout", "\n<bash-stderr", "\n<recommended_plugins",
		"\n<workspace", "\n<context", "\n<session_context",
		"\n<system-", "\n[image]", "\n# Files pasted by the user",
		"\n# Files mentioned by the user", "\n# Context from my IDE setup:", "\n## Referenced ChatGPT conversation",
		"\nIMPORTANT: Do NOT read", "\nCaveat: The messages below", "\nThe following is the Codex agent history",
		"\n[Request interrupted by user",
	} {
		if strings.Contains(body, marker) {
			return true
		}
	}
	return false
}
