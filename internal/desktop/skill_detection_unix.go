//go:build !windows

package desktop

import (
	"os"
	"path/filepath"
)

func skillSearchPath(home string) ([]string, error) {
	dirs := filepath.SplitList(os.Getenv("PATH"))
	for _, dir := range []string{".local/bin", ".bun/bin", ".npm-global/bin", ".cargo/bin"} {
		dirs = append(dirs, filepath.Join(home, filepath.FromSlash(dir)))
	}
	dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin", "/snap/bin")
	shell, err := userShell()
	if err != nil {
		return dirs, err
	}
	script := `printf '\000WINGSH_TOOLS_PATH\000%s\000' "$PATH"`
	if filepath.Base(shell) == "fish" {
		script = `printf '\000WINGSH_TOOLS_PATH\000%s\000' (string join : $PATH)`
	}
	value, err := shellValue(shell, "WINGSH_TOOLS_PATH", script)
	// The login environment is authoritative; inherited and standard locations
	// still provide evidence when shell startup fails, with the failure reported.
	return append(filepath.SplitList(value), dirs...), err
}
