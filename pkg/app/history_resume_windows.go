package app

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/Zker67/pro-memory/internal/historysource"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func hasResumeProtocol(scheme string) bool {
	k, err := registry.OpenKey(registry.CLASSES_ROOT, scheme, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	_, _, err = k.GetStringValue("URL Protocol")
	return err == nil
}

// Resolve the program before entering a project. Never run an editor's
// .cmd shim with a transcript-controlled project path.
func installedIDE(folder, exe string) string {
	for _, base := range []string{filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs"), os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)")} {
		path := filepath.Join(base, folder, exe)
		if filepath.IsAbs(base) && !strings.HasPrefix(filepath.ToSlash(base), "//") {
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
				return path
			}
		}
	}
	return findResumeProgram(exe)
}

func localResumeTargets(host string, a HistoryActions) []resumeTarget {
	var out []resumeTarget
	if a.ResumeLink != "" && (host == "codex" || host == "alma") && hasResumeProtocol(host) {
		out = append(out, resumeTarget{id: host, name: map[string]string{"codex": "Codex", "alma": "Alma"}[host], kind: "desktop"})
	}
	if a.ResumeCommand == "" {
		return out
	}
	name, _, _ := strings.Cut(a.ResumeCommand, " ")
	client := findResumeProgram(name + ".exe")
	if client == "" {
		client = findResumeProgram(name + ".cmd")
	}
	if client != "" && safePSLiteral(client) {
		if pwsh := findResumeProgram("pwsh.exe"); pwsh != "" {
			out = append(out, resumeTarget{"pwsh", "PowerShell", "terminal", pwsh, client})
		}
		if sys, err := windows.GetSystemDirectory(); err == nil {
			ps := filepath.Join(sys, "WindowsPowerShell", "v1.0", "powershell.exe")
			if _, err := os.Stat(ps); err == nil {
				out = append(out, resumeTarget{"powershell", "Windows PowerShell", "terminal", ps, client})
			}
		}
	}
	for _, ide := range [][4]string{
		{"code", "VS Code", "Microsoft VS Code", "Code.exe"},
		{"cursor", "Cursor", "Cursor", "Cursor.exe"},
		{"kiro", "Kiro", "Kiro", "Kiro.exe"},
		{"windsurf", "Windsurf", "Windsurf", "Windsurf.exe"},
		{"antigravity", "Antigravity", "Antigravity", "Antigravity.exe"},
		{"trae", "Trae", "Trae", "Trae.exe"},
	} {
		if exe := installedIDE(ide[2], ide[3]); exe != "" {
			out = append(out, resumeTarget{ide[0], ide[1], "ide", exe, ""})
		}
	}
	return out
}

func safePSLiteral(value string) bool {
	return value != "" && historysource.SafeName(value) && !strings.ContainsAny(value, "'\"‘’‚‛%!")
}

// The argument grammar is intentionally narrower than either shell's. The
// working directory goes to the OS separately and never becomes script text.
func terminalParams(client, command string) (string, error) {
	parts := strings.Fields(command)
	if len(parts) < 2 || !safePSLiteral(client) {
		return "", errResume
	}
	for _, arg := range parts[1:] {
		for _, c := range arg {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("-.=_", c)) {
				return "", errResume
			}
		}
	}
	script := "& '" + client + "' '" + strings.Join(parts[1:], "' '") + "'"
	return windows.ComposeCommandLine([]string{"-NoLogo", "-NoProfile", "-NoExit", "-Command", script}), nil
}

func startResume(dst resumeTarget, a HistoryActions) error {
	_, project := historysource.CheckedOrigin(a)
	switch dst.kind {
	case "ide":
		return startResumeProcess("", dst.program, project)
	case "desktop":
		if !strings.HasPrefix(a.ResumeLink, "codex://threads/") && !strings.HasPrefix(a.ResumeLink, "alma://thread/") {
			return errResume
		}
		return windows.ShellExecute(0, nil, windows.StringToUTF16Ptr(a.ResumeLink), nil, nil, windows.SW_SHOWNORMAL)
	case "terminal":
		params, err := terminalParams(dst.client, a.ResumeCommand)
		if err != nil {
			return err
		}
		return windows.ShellExecute(0, nil, windows.StringToUTF16Ptr(dst.program), windows.StringToUTF16Ptr(params), windows.StringToUTF16Ptr(project), windows.SW_SHOWNORMAL)
	}
	return errResume
}
