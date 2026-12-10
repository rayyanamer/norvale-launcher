package launcher

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

var instanceDirectoryFolders = []string{"mods", "saves", "resourcepacks", "screenshots", "shaderpacks", "logs", "config"}

func expandUserPath(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if value == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
		return value
	}
	if strings.HasPrefix(value, "~/") || strings.HasPrefix(value, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, value[2:])
		}
	}
	return value
}

func validateGamePath(value string) (string, error) {
	value = expandUserPath(value)
	if value == "" {
		return "", nil
	}
	if strings.ContainsRune(value, '\x00') {
		return "", fmt.Errorf("custom game path contains an invalid character")
	}
	if strings.ContainsAny(value, "\r\n") {
		return "", fmt.Errorf("custom game path cannot contain newlines")
	}

	abs, err := filepath.Abs(value)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	// Refuse to turn a filesystem root into a game directory. Individual custom
	// directories anywhere else on the system are intentionally supported.
	if filepath.Dir(abs) == abs {
		return "", fmt.Errorf("custom game path cannot be a filesystem root")
	}
	if info, err := os.Stat(abs); err == nil {
		if !info.IsDir() {
			return "", fmt.Errorf("custom game path points to a file")
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	return abs, nil
}

func ensureGameDirectory(gameDir string) error {
	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		return err
	}
	for _, folder := range instanceDirectoryFolders {
		if err := os.MkdirAll(filepath.Join(gameDir, folder), 0o755); err != nil {
			return err
		}
	}
	return nil
}

func openDirectory(path string) error {
	var command *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		command = exec.Command("explorer.exe", path)
	case "darwin":
		command = exec.Command("open", path)
	default:
		command = exec.Command("xdg-open", path)
	}
	return command.Start()
}
