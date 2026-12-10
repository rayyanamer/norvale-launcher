package launcher

import (
	"os"
	"path/filepath"
	"time"
)

type SavedWorld struct {
	InstanceID   string    `json:"instanceID"`
	InstanceName string    `json:"instanceName"`
	Name         string    `json:"name"`
	Path         string    `json:"path"`
	LastPlayed   time.Time `json:"lastPlayed,omitempty"`
}

func (s *Service) ListSavedWorlds() []SavedWorld {
	s.mu.Lock()
	instances := append([]Instance{}, s.state.Instances...)
	s.mu.Unlock()

	worlds := []SavedWorld{}
	for _, instance := range instances {
		gameDir, err := s.instanceGameDir(instance.ID)
		if err != nil {
			continue
		}
		savesDir := filepath.Join(gameDir, "saves")
		entries, err := os.ReadDir(savesDir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			worldDir := filepath.Join(savesDir, entry.Name())
			if _, err := os.Stat(filepath.Join(worldDir, "level.dat")); err != nil {
				// A newly-created world may not have level.dat until Minecraft writes it.
				if !os.IsNotExist(err) {
					continue
				}
			}
			name := entry.Name()
			var lastPlayed time.Time
			if info, err := entry.Info(); err == nil {
				lastPlayed = info.ModTime()
			}
			worlds = append(worlds, SavedWorld{
				InstanceID:   instance.ID,
				InstanceName: instance.Name,
				Name:         name,
				Path:         worldDir,
				LastPlayed:   lastPlayed,
			})
		}
	}
	return worlds
}
