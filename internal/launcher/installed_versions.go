package launcher

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ListInstalledVersions returns only vanilla Minecraft versions whose official
// version JSON + client.jar are cached. Mod-loader profiles inherit one of these
// versions and are intentionally omitted from the game-version picker.
func (m *Minecraft) ListInstalledVersions() []VersionInfo {
	entries, err := os.ReadDir(m.versionRoot())
	if err != nil {
		return []VersionInfo{}
	}
	versions := []VersionInfo{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		versionDir := filepath.Join(m.versionRoot(), entry.Name())
		if _, err := os.Stat(filepath.Join(versionDir, "client.jar")); err != nil {
			continue
		}
		data, err := os.ReadFile(filepath.Join(versionDir, "version.json"))
		if err != nil {
			continue
		}
		var version VersionJSON
		if json.Unmarshal(data, &version) != nil {
			continue
		}
		id := version.ID
		if id == "" {
			id = entry.Name()
		}
		if strings.TrimSpace(id) == "" {
			continue
		}
		versions = append(versions, VersionInfo{ID: id, Type: version.Type, ReleaseTime: version.ReleaseTime})
	}
	sort.SliceStable(versions, func(i, j int) bool { return versions[i].ReleaseTime.After(versions[j].ReleaseTime) })
	return versions
}

func (s *Service) ListInstalledVersions() []VersionInfo { return s.minecraft.ListInstalledVersions() }
