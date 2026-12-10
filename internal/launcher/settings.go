package launcher

import (
	"fmt"
	"os"
	"strings"
)

type LauncherSettings struct {
	DefaultRAM        int    `json:"defaultRAM"`
	JavaPath          string `json:"javaPath,omitempty"`
	DownloadWorkers   int    `json:"downloadWorkers"`
	ShowReleases      bool   `json:"showReleases"`
	ShowSnapshots     bool   `json:"showSnapshots"`
	ClearLogsOnLaunch bool   `json:"clearLogsOnLaunch"`
	Animations        bool   `json:"animations"`
	DefaultModLoader  string `json:"defaultModLoader,omitempty"`
}

func DefaultSettings() LauncherSettings {
	return LauncherSettings{DefaultRAM: 2048, DownloadWorkers: 12, ShowReleases: true, ShowSnapshots: true, Animations: true, DefaultModLoader: ModLoaderVanilla}
}

func normalizeSettings(settings LauncherSettings) (LauncherSettings, error) {
	if settings.DefaultRAM == 0 {
		settings.DefaultRAM = 2048
	}
	settings.DefaultRAM = clampRAM(settings.DefaultRAM)
	if settings.DownloadWorkers == 0 {
		settings.DownloadWorkers = 12
	}
	if settings.DownloadWorkers < 4 {
		settings.DownloadWorkers = 4
	}
	if settings.DownloadWorkers > 32 {
		settings.DownloadWorkers = 32
	}
	settings.JavaPath = strings.TrimSpace(settings.JavaPath)
	if settings.JavaPath != "" {
		if strings.ContainsAny(settings.JavaPath, "\x00\r\n") {
			return settings, fmt.Errorf("invalid Java path")
		}
		if info, err := os.Stat(settings.JavaPath); err == nil {
			if info.IsDir() {
				return settings, fmt.Errorf("Java path points to a directory; choose the java executable")
			}
		} else if !os.IsNotExist(err) {
			return settings, err
		}
	}
	settings.DefaultModLoader = normalizeModLoader(settings.DefaultModLoader)
	if !validModLoader(settings.DefaultModLoader) {
		return settings, fmt.Errorf("unsupported default mod loader")
	}
	return settings, nil
}

func (s *Service) GetSettings() LauncherSettings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state.Settings
}
func (s *Service) SetSettings(settings LauncherSettings) (LauncherSettings, error) {
	settings, err := normalizeSettings(settings)
	if err != nil {
		return settings, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.Settings = settings
	s.applySettingsLocked()
	if err := s.saveLocked(); err != nil {
		return settings, err
	}
	return settings, nil
}
func (s *Service) ResetSettings() (LauncherSettings, error) { return s.SetSettings(DefaultSettings()) }
func (s *Service) applySettingsLocked() {
	s.minecraft.DownloadWorkers = s.state.Settings.DownloadWorkers
	s.minecraft.JavaPath = s.state.Settings.JavaPath
}
