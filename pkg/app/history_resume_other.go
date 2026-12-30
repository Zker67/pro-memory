//go:build !windows

package app

import (
	"runtime"
	"strings"

	"github.com/Zker67/pro-memory/internal/historysource"
)

func localResumeTargets(host string, a HistoryActions) []resumeTarget {
	var out []resumeTarget
	if a.ResumeLink != "" && (host == "codex" || host == "alma") {
		opener := "xdg-open"
		if runtime.GOOS == "darwin" {
			opener = "open"
		}
		if exe := findResumeProgram(opener); exe != "" {
			out = append(out, resumeTarget{host, map[string]string{"codex": "Codex", "alma": "Alma"}[host], "desktop", exe, ""})
		}
	}
	if a.ResumeCommand == "" {
		return out
	}
	name, _, _ := strings.Cut(a.ResumeCommand, " ")
	if client := findResumeProgram(name); client != "" {
		for _, term := range []string{"x-terminal-emulator", "gnome-terminal", "konsole", "kitty", "alacritty"} {
			if exe := findResumeProgram(term); exe != "" {
				out = append(out, resumeTarget{term, term, "terminal", exe, client})
			}
		}
	}
	for _, ide := range [][2]string{{"code", "VS Code"}, {"cursor", "Cursor"}, {"kiro", "Kiro"}, {"windsurf", "Windsurf"}, {"antigravity", "Antigravity"}, {"trae", "Trae"}} {
		if exe := findResumeProgram(ide[0]); exe != "" {
			out = append(out, resumeTarget{ide[0], ide[1], "ide", exe, ""})
		}
	}
	return out
}

func startResume(dst resumeTarget, a HistoryActions) error {
	_, project := historysource.CheckedOrigin(a)
	switch dst.kind {
	case "desktop":
		return startResumeProcess("", dst.program, a.ResumeLink)
	case "ide":
		return startResumeProcess("", dst.program, project)
	case "terminal":
		args := []string{"-e", dst.client}
		switch dst.id {
		case "gnome-terminal":
			args[0] = "--"
		case "kitty":
			args = args[1:]
		}
		return startResumeProcess(project, dst.program, append(args, strings.Fields(a.ResumeCommand)[1:]...)...)
	}
	return errResume
}
