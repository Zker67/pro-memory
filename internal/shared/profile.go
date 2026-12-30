package shared

import (
	"context"
	"errors"

	"github.com/Zker67/pro-memory/internal/redact"
	"github.com/Zker67/pro-memory/internal/store"
)

type ProfileInput struct {
	CharOffset int `json:"char_offset,omitempty" jsonschema:"Resume from next_char. Defaults to zero."`
	Chars      int `json:"chars,omitempty" jsonschema:"Number of characters, up to 4096. Defaults to 1000."`
}

type ProfilePage struct {
	Available        bool   `json:"available"`
	InjectionEnabled bool   `json:"injection_enabled"`
	Body             string `json:"body"`
	TotalChars       int    `json:"total_chars"`
	NextChar         int    `json:"next_char,omitempty"`
}

// GlobalProfile reads the same curated text as SessionStart. Active facts
// not included in this profile remain available separately through Search.
func (s *Service) GlobalProfile(ctx context.Context, offset, chars int) (ProfilePage, error) {
	if err := ctx.Err(); err != nil {
		return ProfilePage{}, err
	}
	if offset < 0 || chars < 0 || chars > 4096 {
		return ProfilePage{}, errors.New("全局记忆每次最多读取 4096 字，起点不能为负")
	}
	if chars == 0 {
		chars = 1000
	}
	cfg, err := s.config()
	if err != nil {
		return ProfilePage{}, err
	}
	md, err := store.ReadOpeningProfile(s.home)
	if err != nil {
		return ProfilePage{}, errors.New("无法读取全局档案，请检查本机文件权限")
	}
	text := []rune(redact.Sanitize(md))
	n := len(text)
	if offset > 0 && offset >= n {
		return ProfilePage{}, errors.New("全局记忆位置已失效，请从头读取")
	}
	end := min(n, offset+chars)
	out := ProfilePage{Available: n > 0, InjectionEnabled: cfg.Injection.Enabled, Body: string(text[offset:end]), TotalChars: n}
	if end < n {
		out.NextChar = end
	}
	return out, nil
}
