package shared

import (
	"context"

	"github.com/Zker67/pro-memory/internal/nativememory"
)

// NativeInspect is a local reader operation, not a remote search tool.
// It shares NativeRead's authorization and post-I/O revocation checks.
func (s *Service) NativeInspect(ctx context.Context, grant, ref, version, term string) (nativememory.Inspection, error) {
	if _, err := s.nativeRange(""); err != nil {
		return nativememory.Inspection{}, err
	}
	g, err := s.grant(ctx, grant)
	if err != nil {
		return nativememory.Inspection{}, err
	}
	out, err := nativememory.Inspect(ctx, g, ref, version, term)
	if err != nil {
		return nativememory.Inspection{}, err
	}
	if live, err := s.grant(ctx, g.ID); err != nil || live != g {
		return nativememory.Inspection{}, errSource
	}
	return out, ctx.Err()
}
