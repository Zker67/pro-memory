package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Zker67/pro-memory/internal/historysource"
	"github.com/Zker67/pro-memory/internal/native"
)

// A choice is a description and an opaque binding to the checked origin.
// No command, URI, or directory supplied by the view is ever executed.
type HistoryResumeChoice struct {
	ID, Label, Detail string
	Desktop           bool
	binding           resumeBinding
}
type HistoryResumeMenu struct {
	Key, Project, Command, Link, Notice string
	Choices                             []HistoryResumeChoice
}
type resumeBinding struct {
	action        HistoryActions
	target        resumeTarget
	host, session string
}
type resumeTarget struct {
	id, name, kind, program, client string
}
type resumePlatform struct {
	targets func(host string, a HistoryActions) []resumeTarget
	start   func(resumeTarget, HistoryActions) error
}

var errResume = errors.New("续聊方式或来源已变化，请重新选择")

func (s *Service) HistoryResume(ctx context.Context, t HistoryThread) (HistoryResumeMenu, error) {
	return s.resumeMenu(ctx, t, localResumeTargets)
}

func (s *Service) resumeMenu(ctx context.Context, t HistoryThread, discover func(string, HistoryActions) []resumeTarget) (HistoryResumeMenu, error) {
	a, err := s.HistoryActions(ctx, t)
	if err != nil {
		return HistoryResumeMenu{}, err
	}
	if a.ResumeCommand == "" && a.ResumeLink == "" {
		return HistoryResumeMenu{}, errResume
	}
	host := SourceBase(t.Host)
	menu := HistoryResumeMenu{Key: host + "/cli", Command: a.ResumeCommand, Link: a.ResumeLink}
	if strings.HasSuffix(strings.ToLower(strings.TrimSpace(t.Source)), "desktop") || host == "alma" {
		menu.Key = host + "/desktop"
	}
	root, project := historysource.CheckedOrigin(a)
	if host == "alma" && !historysource.SamePath(a.SourcePath, filepath.Join(root, "chat_threads.db")) {
		menu.Notice = "此会话来自备份，无法确认当前账号中仍有原会话。"
		return menu, nil
	}
	if t.Host != host || historysource.RequiresProfileSwitch(a) || !historysource.CurrentProfile(host, root) {
		menu.Notice = "请切换到原账号或原配置目录后手动续聊。"
		return menu, nil
	}
	if historysource.SafeName(project) && filepath.Clean(project) == project && native.LocalDirectory(project) {
		menu.Project = project
	}
	if err := ctx.Err(); err != nil {
		return HistoryResumeMenu{}, err
	}
	for _, dst := range discover(host, a) {
		c := HistoryResumeChoice{ID: dst.id, Label: dst.name, binding: resumeBinding{a, dst, t.Host, t.Session}}
		switch dst.kind {
		case "desktop":
			if a.ResumeLink == "" {
				continue
			}
			c.Desktop = true
			c.Detail = "桌面端 · 打开原会话"
		case "terminal", "ide":
			if menu.Project == "" || a.ResumeCommand == "" {
				continue
			}
			c.Detail = "终端 · 在原目录运行续聊命令"
			if dst.kind == "ide" {
				c.Detail = "IDE · 打开项目并复制命令，请粘贴到内置终端"
			}
		default:
			continue
		}
		menu.Choices = append(menu.Choices, c)
	}
	if menu.Project == "" && a.ResumeCommand != "" {
		menu.Notice = "无法确认唯一的本机项目目录，请在原目录手动续聊。"
	} else if len(menu.Choices) == 0 {
		menu.Notice = "未找到可直接打开的客户端，请手动续聊。"
	}
	return menu, ctx.Err()
}

// Select only a currently available destination. A stale preference cannot
// become a program path. Remember desktop and non-desktop sources separately.
func (m HistoryResumeMenu) Preferred(saved, last string) int {
	for _, id := range []string{saved, "desktop", last, "terminal", "ide"} {
		if id == "desktop" && !strings.HasSuffix(m.Key, "/desktop") {
			continue
		}
		for i, c := range m.Choices {
			if c.ID == id || id == "desktop" && c.Desktop || id == "terminal" && c.binding.target.kind == "terminal" || id == "ide" && c.binding.target.kind == "ide" {
				return i
			}
		}
	}
	return 0
}

// ResumeHistory rechecks the grant, project, file generation, target and
// executable after confirmation. Only IDE handoff returns clipboard text.
func (s *Service) ResumeHistory(ctx context.Context, t HistoryThread, choice HistoryResumeChoice) (string, error) {
	return s.launchHistory(ctx, t, choice, resumePlatform{localResumeTargets, startResume})
}

func (s *Service) launchHistory(ctx context.Context, t HistoryThread, choice HistoryResumeChoice, platform resumePlatform) (string, error) {
	menu, err := s.resumeMenu(ctx, t, platform.targets)
	if err != nil {
		return "", err
	}
	for _, live := range menu.Choices {
		if live != choice {
			continue
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		b := live.binding
		// A PATH lookup or OS handler probe may take long enough for a
		// grant or file to change. Serialize only the final check and start
		// with local settings changes. The child outlives this lock.
		s.cfgWrite.Lock()
		defer s.cfgWrite.Unlock()
		verified, err := s.HistoryActions(ctx, t)
		if err != nil {
			return "", err
		}
		root, project := historysource.CheckedOrigin(verified)
		if verified != b.action || !historysource.CurrentProfile(b.host, root) ||
			!live.Desktop && !native.LocalDirectory(project) {
			return "", errResume
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if err := platform.start(b.target, verified); err != nil {
			return "", errors.New("无法启动所选客户端，请检查安装或手动续聊")
		}
		if b.target.kind == "ide" {
			return menu.Command, nil
		}
		return "", nil
	}
	return "", errResume
}

func findResumeProgram(name string) string {
	path, err := exec.LookPath(name)
	if err != nil || !filepath.IsAbs(path) || !historysource.SafeName(path) || strings.HasPrefix(filepath.ToSlash(path), "//") {
		return ""
	}
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return path
}

func startResumeProcess(dir, program string, args ...string) error {
	cmd := exec.Command(program, args...)
	cmd.Dir = dir
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
