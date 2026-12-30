package shared

import (
	"errors"
	"slices"
)

var errNativeScope = errors.New("请在当前项目或服务启动范围内查询原生记忆")

// WithNativeScope is for the local launcher. A request may only narrow it.
func (s *Service) WithNativeScope(scope string) *Service {
	c := *s
	c.nativeScope = scope
	return &c
}

func (s *Service) nativeRange(scope string) (string, error) {
	scopes := []string{"project", "realm", "all"}
	ceiling := s.nativeScope
	if ceiling == "" {
		ceiling = "project"
	}
	if scope == "" {
		scope = ceiling
	}
	if n := slices.Index(scopes, scope); n < 0 || n > slices.Index(scopes, ceiling) || scope == "realm" && s.current.Key == "" {
		return "", errNativeScope
	}
	return scope, nil
}
