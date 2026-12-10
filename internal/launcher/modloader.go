package launcher

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const (
	ModLoaderVanilla = "vanilla"
	ModLoaderFabric  = "fabric"
	ModLoaderQuilt   = "quilt"
)

func validModLoader(loader string) bool {
	switch loader {
	case "", ModLoaderVanilla, ModLoaderFabric, ModLoaderQuilt:
		return true
	default:
		return false
	}
}

func normalizeModLoader(loader string) string {
	loader = strings.ToLower(strings.TrimSpace(loader))
	if loader == "" {
		return ModLoaderVanilla
	}
	return loader
}

func validateModLoaderVersion(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	if len(value) > 128 {
		return "", fmt.Errorf("mod loader version is too long")
	}
	if strings.ContainsAny(value, "\x00\r\n") {
		return "", fmt.Errorf("invalid mod loader version")
	}
	return value, nil
}

// LoadVersionForInstance returns a vanilla or mod-loader profile while keeping
// Minecraft's client, assets, logging, natives, and downloads from the base
// version. Fabric and Quilt publish ready-to-merge launcher profiles.
func (m *Minecraft) LoadVersionForInstance(ctx context.Context, instance Instance) (*VersionJSON, error) {
	loader := normalizeModLoader(instance.ModLoader)
	if loader == ModLoaderVanilla {
		return m.LoadVersion(ctx, instance.Version)
	}

	base, err := m.LoadVersion(ctx, instance.Version)
	if err != nil {
		return nil, err
	}

	var loaderProfile *VersionJSON
	switch loader {
	case ModLoaderFabric:
		loaderProfile, err = m.loadFabricLikeProfile(ctx, instance.Version, loader, instance.ModLoaderVersion,
			"https://meta.fabricmc.net/v2", "fabric-loader", "fabric-loader-%s-%s")
	case ModLoaderQuilt:
		loaderProfile, err = m.loadFabricLikeProfile(ctx, instance.Version, loader, instance.ModLoaderVersion,
			"https://meta.quiltmc.org/v3", "quilt-loader", "quilt-loader-%s-%s")
	default:
		return nil, fmt.Errorf("unsupported mod loader %q", instance.ModLoader)
	}
	if err != nil {
		return nil, err
	}
	return mergeLoaderProfile(base, loaderProfile), nil
}

func (m *Minecraft) loadFabricLikeProfile(ctx context.Context, minecraftVersion, loader, loaderVersion, apiRoot, loaderName, idFormat string) (*VersionJSON, error) {
	loaderVersion = strings.TrimSpace(loaderVersion)
	minecraftVersion = strings.TrimSpace(minecraftVersion)
	if minecraftVersion == "" {
		return nil, fmt.Errorf("Minecraft version is required")
	}

	var profileID string
	if loaderVersion != "" {
		profileID = fmt.Sprintf(idFormat, loaderVersion, minecraftVersion)
	}

	// Fully cached loader profiles launch without contacting metadata servers.
	if profileID != "" {
		if cached, ok := readCachedVersion(m.versionCachePath(profileID)); ok {
			return cached, nil
		}
	}
	if loaderVersion == "" {
		// Reuse any cached loader for this Minecraft version when offline.
		if cached, ok := findCachedLoaderProfile(m.versionRoot(), loaderName, minecraftVersion); ok {
			return cached, nil
		}
		resolvedVersion, err := m.latestLoaderVersion(ctx, apiRoot, minecraftVersion)
		if err != nil {
			return nil, err
		}
		loaderVersion = resolvedVersion
		profileID = fmt.Sprintf(idFormat, loaderVersion, minecraftVersion)
		if cached, ok := readCachedVersion(m.versionCachePath(profileID)); ok {
			return cached, nil
		}
	}

	escapedMinecraft := url.PathEscape(minecraftVersion)
	escapedLoader := url.PathEscape(loaderVersion)
	profileURL := fmt.Sprintf("%s/versions/loader/%s/%s/profile/json", strings.TrimSuffix(apiRoot, "/"), escapedMinecraft, escapedLoader)

	data, err := fetchURL(ctx, m.HTTP, profileURL, 8<<20)
	if err != nil {
		if cached, ok := readCachedVersion(m.versionCachePath(profileID)); ok {
			return cached, nil
		}
		return nil, fmt.Errorf("could not fetch %s profile: %w", loader, err)
	}
	var profile VersionJSON
	if err := json.Unmarshal(normalizeLoaderTime(data), &profile); err != nil {
		return nil, fmt.Errorf("invalid %s profile: %w", loader, err)
	}
	if profile.ID == "" {
		profile.ID = profileID
	}
	if profile.MainClass == "" {
		return nil, fmt.Errorf("%s profile has no mainClass", loader)
	}
	if profileID == "" {
		profileID = profile.ID
	}

	if cachePath := m.versionCachePath(profile.ID); cachePath != "" {
		if err := os.MkdirAll(filepath.Dir(cachePath), 0o755); err == nil {
			_ = atomicWriteFile(cachePath, data, 0o644)
		}
	}
	return &profile, nil
}

func normalizeLoaderTime(data []byte) []byte {
	data = bytes.ReplaceAll(data, []byte("+0000"), []byte("+00:00"))
	data = bytes.ReplaceAll(data, []byte("-0000"), []byte("-00:00"))
	return data
}

func readCachedVersion(path string) (*VersionJSON, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var version VersionJSON
	if json.Unmarshal(data, &version) != nil || version.MainClass == "" {
		return nil, false
	}
	return &version, true
}

func findCachedLoaderProfile(versionRoot, loaderName, minecraftVersion string) (*VersionJSON, bool) {
	entries, err := os.ReadDir(versionRoot)
	if err != nil {
		return nil, false
	}
	suffix := "-" + minecraftVersion
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), loaderName+"-") || !strings.HasSuffix(entry.Name(), suffix) {
			continue
		}
		if cached, ok := readCachedVersion(versionRoot + string(os.PathSeparator) + entry.Name() + string(os.PathSeparator) + "version.json"); ok {
			return cached, true
		}
	}
	return nil, false
}

func (m *Minecraft) latestLoaderVersion(ctx context.Context, apiRoot, minecraftVersion string) (string, error) {
	listURL := fmt.Sprintf("%s/versions/loader/%s", strings.TrimSuffix(apiRoot, "/"), url.PathEscape(minecraftVersion))
	data, err := fetchURL(ctx, m.HTTP, listURL, 4<<20)
	if err != nil {
		return "", err
	}
	var rows []struct {
		Loader struct {
			Version string `json:"version"`
			Stable  bool   `json:"stable"`
		} `json:"loader"`
	}
	if err := json.Unmarshal(data, &rows); err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return "", fmt.Errorf("no loader versions available for Minecraft %s", minecraftVersion)
	}
	for _, row := range rows {
		if row.Loader.Version != "" && row.Loader.Stable {
			return row.Loader.Version, nil
		}
	}
	for _, row := range rows {
		if row.Loader.Version != "" {
			return row.Loader.Version, nil
		}
	}
	return "", fmt.Errorf("no usable loader version returned")
}

func mergeLoaderProfile(base, loader *VersionJSON) *VersionJSON {
	merged := *base
	merged.ID = loader.ID
	if loader.MainClass != "" {
		merged.MainClass = loader.MainClass
	}
	merged.Libraries = append(append([]Library{}, base.Libraries...), loader.Libraries...)
	merged.MinecraftArguments = loader.MinecraftArguments

	var baseGame, baseJVM, loaderGame, loaderJVM []Argument
	if base.Arguments != nil {
		baseGame = base.Arguments.Game
		baseJVM = base.Arguments.JVM
	}
	if loader.Arguments != nil {
		loaderGame = loader.Arguments.Game
		loaderJVM = loader.Arguments.JVM
	}
	if loader.Arguments != nil || base.Arguments != nil {
		merged.Arguments = &VersionArguments{Game: append(append([]Argument{}, baseGame...), loaderGame...), JVM: append(append([]Argument{}, baseJVM...), loaderJVM...)}
		if loader.MinecraftArguments != "" {
			merged.Arguments = nil
		}
	} else {
		merged.Arguments = nil
	}
	if loader.Type != "" {
		merged.Type = loader.Type
	}
	if loader.JavaVersion.MajorVersion > 0 {
		merged.JavaVersion = loader.JavaVersion
	}
	return &merged
}
