package launcher

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	VersionManifestURL         = "https://piston-meta.mojang.com/mc/game/version_manifest_v2.json"
	VersionManifestFallbackURL = "https://launchermeta.mojang.com/mc/game/version_manifest_v2.json"
	AssetsDownloadURL          = "https://resources.download.minecraft.net"
)

type Minecraft struct {
	CacheRoot       string
	HTTP            *http.Client
	JavaPath        string
	DownloadWorkers int
}

func NewMinecraft(cacheRoot string) *Minecraft {
	return &Minecraft{CacheRoot: cacheRoot, HTTP: defaultHTTPClient()}
}

func (m *Minecraft) libraryRoot() string { return filepath.Join(m.CacheRoot, "libraries") }
func (m *Minecraft) versionRoot() string { return filepath.Join(m.CacheRoot, "versions") }
func (m *Minecraft) assetsRoot() string  { return filepath.Join(m.CacheRoot, "assets") }

func (m *Minecraft) manifestCachePath() string {
	return filepath.Join(m.CacheRoot, "manifests", "version_manifest_v2.json")
}

func (m *Minecraft) versionCachePath(versionID string) string {
	// Version IDs come from Mojang, but sanitise anyway before constructing paths.
	dir, err := safeJoin(m.versionRoot(), versionID)
	if err != nil {
		dir = filepath.Join(m.versionRoot(), safeSlug(versionID))
	}
	return filepath.Join(dir, "version.json")
}

func (m *Minecraft) versionJarPath(versionID string) string {
	dir := filepath.Dir(m.versionCachePath(versionID))
	return filepath.Join(dir, "client.jar")
}

type VersionManifest struct {
	Latest   LatestVersions `json:"latest"`
	Versions []VersionEntry `json:"versions"`
}

type LatestVersions struct {
	Release  string `json:"release"`
	Snapshot string `json:"snapshot"`
}

type VersionEntry struct {
	ID          string    `json:"id"`
	Type        string    `json:"type"`
	URL         string    `json:"url"`
	Time        time.Time `json:"time"`
	ReleaseTime time.Time `json:"releaseTime"`
	SHA1        string    `json:"sha1"`
	Size        int64     `json:"size"`
}

type VersionJSON struct {
	ID                 string            `json:"id"`
	Type               string            `json:"type"`
	MainClass          string            `json:"mainClass"`
	MinecraftArguments string            `json:"minecraftArguments"`
	Arguments          *VersionArguments `json:"arguments"`
	AssetIndex         AssetIndex        `json:"assetIndex"`
	Assets             string            `json:"assets"`
	Downloads          VersionDownloads  `json:"downloads"`
	Libraries          []Library         `json:"libraries"`
	JavaVersion        JavaVersion       `json:"javaVersion"`
	Logging            LoggingConfig     `json:"logging"`
	ReleaseTime        time.Time         `json:"releaseTime"`
	Time               time.Time         `json:"time"`
}

type VersionArguments struct {
	Game []Argument `json:"game"`
	JVM  []Argument `json:"jvm"`
}

type Argument struct {
	Value []string `json:"-"`
	Rules []Rule   `json:"rules"`
}

func (a *Argument) UnmarshalJSON(data []byte) error {
	var plain string
	if err := json.Unmarshal(data, &plain); err == nil {
		a.Value = []string{plain}
		a.Rules = nil
		return nil
	}
	var object struct {
		Value json.RawMessage `json:"value"`
		Rules []Rule          `json:"rules"`
	}
	if err := json.Unmarshal(data, &object); err != nil {
		return err
	}
	a.Rules = object.Rules
	a.Value = nil
	if len(object.Value) == 0 || string(object.Value) == "null" {
		return nil
	}
	var one string
	if err := json.Unmarshal(object.Value, &one); err == nil {
		a.Value = []string{one}
		return nil
	}
	var many []string
	if err := json.Unmarshal(object.Value, &many); err == nil {
		a.Value = many
		return nil
	}
	var rawMany []any
	if err := json.Unmarshal(object.Value, &rawMany); err != nil {
		return err
	}
	for _, value := range rawMany {
		if text, ok := value.(string); ok {
			a.Value = append(a.Value, text)
		}
	}
	return nil
}

type AssetIndex struct {
	ID             string `json:"id"`
	SHA1           string `json:"sha1"`
	Size           int64  `json:"size"`
	TotalSize      int64  `json:"totalSize"`
	URL            string `json:"url"`
	Virtual        bool   `json:"virtual"`
	MapToResources bool   `json:"map_to_resources"`
}

type VersionDownloads struct {
	Client         *Artifact `json:"client"`
	ClientMappings *Artifact `json:"client_mappings"`
	Server         *Artifact `json:"server"`
}

type JavaVersion struct {
	Component    string `json:"component"`
	MajorVersion int    `json:"majorVersion"`
}

type LoggingConfig struct {
	Client *LoggingClient `json:"client"`
}

type LoggingClient struct {
	Argument string   `json:"argument"`
	File     Artifact `json:"file"`
	Type     string   `json:"type"`
}

type AssetIndexJSON struct {
	Objects        map[string]AssetObject `json:"objects"`
	Virtual        bool                   `json:"virtual"`
	MapToResources bool                   `json:"map_to_resources"`
}

type AssetObject struct {
	Hash string `json:"hash"`
	Size int64  `json:"size"`
}

func (m *Minecraft) ListVersions(ctx context.Context) (VersionList, error) {
	cachePath := m.manifestCachePath()
	cached, cachedErr := readVersionManifest(cachePath)

	var manifest *VersionManifest
	offline := false
	cachedFlag := false

	remote, err := m.fetchRemoteManifest(ctx)
	if err != nil {
		if cachedErr != nil {
			return VersionList{}, fmt.Errorf("could not fetch version manifest and no valid cache is available: %w", err)
		}
		manifest = cached
		offline = true
		cachedFlag = true
	} else {
		manifest = &remote.VersionManifest
		if err := atomicWriteFile(cachePath, remote.raw, 0o644); err != nil {
			// A read-only cache must not prevent online launching.
			offline = false
		}
	}

	versions := make([]VersionInfo, 0, len(manifest.Versions))
	for _, entry := range manifest.Versions {
		if entry.ID == "" {
			continue
		}
		versions = append(versions, VersionInfo{
			ID:          entry.ID,
			Type:        entry.Type,
			ReleaseTime: entry.ReleaseTime,
			URL:         entry.URL,
			SHA1:        entry.SHA1,
		})
	}
	// Newest first for a simple version picker.
	for i := 0; i < len(versions); i++ {
		for j := i + 1; j < len(versions); j++ {
			if versions[j].ReleaseTime.After(versions[i].ReleaseTime) {
				versions[i], versions[j] = versions[j], versions[i]
			}
		}
	}
	return VersionList{
		Versions:       versions,
		LatestRelease:  manifest.Latest.Release,
		LatestSnapshot: manifest.Latest.Snapshot,
		Cached:         cachedFlag || cachedErr == nil && err != nil,
		Offline:        offline,
	}, nil
}

type remoteManifest struct {
	VersionManifest
	raw []byte
}

func readVersionManifest(path string) (*VersionManifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var manifest VersionManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, err
	}
	if len(manifest.Versions) == 0 {
		return nil, fmt.Errorf("manifest contains no versions")
	}
	return &manifest, nil
}

func (m *Minecraft) fetchRemoteManifest(ctx context.Context) (*remoteManifest, error) {
	var lastErr error
	for _, url := range []string{VersionManifestURL, VersionManifestFallbackURL} {
		data, err := fetchURL(ctx, m.HTTP, url, 32<<20)
		if err != nil {
			lastErr = err
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue
		}
		var manifest VersionManifest
		if err := json.Unmarshal(data, &manifest); err != nil {
			lastErr = err
			continue
		}
		if len(manifest.Versions) == 0 {
			lastErr = fmt.Errorf("manifest contains no versions")
			continue
		}
		return &remoteManifest{VersionManifest: manifest, raw: data}, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no version manifest source available")
	}
	return nil, lastErr
}

func (m *Minecraft) findVersionEntry(ctx context.Context, versionID string) (VersionEntry, error) {
	manifestPath := m.manifestCachePath()
	var manifest *VersionManifest
	if cached, err := readVersionManifest(manifestPath); err == nil {
		manifest = cached
	}
	// A cached version directory can launch without any manifest update. Callers
	// check that first. For a new version, refresh from Mojang.
	if manifest != nil {
		for _, entry := range manifest.Versions {
			if entry.ID == versionID {
				// Prefer cached entry but refresh if its URL is absent.
				if entry.URL != "" {
					return entry, nil
				}
			}
		}
	}
	remote, err := m.fetchRemoteManifest(ctx)
	if err == nil {
		_ = atomicWriteFile(manifestPath, remote.raw, 0o644)
		manifest = &remote.VersionManifest
	} else if manifest == nil {
		return VersionEntry{}, err
	}
	for _, entry := range manifest.Versions {
		if entry.ID == versionID {
			return entry, nil
		}
	}
	return VersionEntry{}, fmt.Errorf("Minecraft version %q was not found", versionID)
}

func (m *Minecraft) LoadVersion(ctx context.Context, versionID string) (*VersionJSON, error) {
	versionID = strings.TrimSpace(versionID)
	if versionID == "" {
		return nil, fmt.Errorf("Minecraft version is required")
	}
	if versionID == "." || versionID == ".." || strings.ContainsAny(versionID, `/\\`) || strings.Contains(versionID, "\x00") {
		return nil, fmt.Errorf("invalid Minecraft version")
	}
	cachePath := m.versionCachePath(versionID)
	if data, err := os.ReadFile(cachePath); err == nil {
		var version VersionJSON
		if json.Unmarshal(data, &version) == nil && version.ID != "" && version.MainClass != "" {
			return &version, nil
		}
	}

	entry, err := m.findVersionEntry(ctx, versionID)
	if err != nil {
		return nil, err
	}
	if entry.URL == "" {
		return nil, fmt.Errorf("Minecraft version %q has no download URL", versionID)
	}
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o755); err != nil {
		return nil, err
	}
	// Invalid cached JSON must not satisfy downloadFile's generic non-empty cache
	// check. Remove only after a source URL has been found.
	_ = os.Remove(cachePath)
	if err := downloadFile(ctx, m.HTTP, DownloadTask{
		URL:   entry.URL,
		Path:  cachePath,
		SHA1:  entry.SHA1,
		Size:  entry.Size,
		Label: "version " + versionID,
	}); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(cachePath)
	if err != nil {
		return nil, err
	}
	var version VersionJSON
	if err := json.Unmarshal(data, &version); err != nil {
		return nil, fmt.Errorf("invalid Minecraft version JSON for %s: %w", versionID, err)
	}
	if version.ID == "" {
		version.ID = versionID
	}
	if version.MainClass == "" {
		return nil, fmt.Errorf("Minecraft version %s has no mainClass", versionID)
	}
	return &version, nil
}

func (m *Minecraft) prepareOld(ctx context.Context, instance Instance, gameDir string, instanceID string, progressFn func(Progress), logFn func(LogLine)) (LaunchCommand, error) {
	if progressFn == nil {
		progressFn = func(Progress) {}
	}
	if logFn == nil {
		logFn = func(LogLine) {}
	}
	_ = instanceID
	version, err := m.LoadVersion(ctx, instance.Version)
	if err != nil {
		return LaunchCommand{}, err
	}
	versionID := version.ID
	if versionID == "" {
		versionID = instance.Version
	}

	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		return LaunchCommand{}, err
	}
	nativesRoot := filepath.Join(gameDir, "natives")
	if err := os.MkdirAll(nativesRoot, 0o755); err != nil {
		return LaunchCommand{}, err
	}
	// Rebuild natives so version switches and crashed launches cannot leave stale
	// shared libraries on java.library.path.
	_ = os.RemoveAll(nativesRoot)
	if err := os.MkdirAll(nativesRoot, 0o755); err != nil {
		return LaunchCommand{}, err
	}

	libraryTasks, libraryClasspath, nativeExtracts, err := LibraryTasks(m.libraryRoot(), version.Libraries, nativesRoot)
	if err != nil {
		return LaunchCommand{}, err
	}
	initialTasks := make([]DownloadTask, 0, len(libraryTasks)+2)
	initialTasks = append(initialTasks, libraryTasks...)

	clientJar := m.versionJarPath(versionID)
	if version.Downloads.Client == nil || version.Downloads.Client.URL == "" {
		if !verifySHA1(clientJar, "") {
			return LaunchCommand{}, fmt.Errorf("Minecraft version %s has no client download", versionID)
		}
	} else {
		client := version.Downloads.Client
		initialTasks = append(initialTasks, DownloadTask{
			URL:   client.URL,
			Path:  clientJar,
			SHA1:  client.SHA1,
			Size:  client.Size,
			Label: "Minecraft client",
		})
	}

	var logConfigArgument string
	if version.Logging.Client != nil && version.Logging.Client.File.URL != "" {
		logName := version.Logging.Client.File.Path
		if logName == "" {
			logName = versionID + "-log4j2.xml"
		}
		logName = safeFileName(logName)
		logPath := filepath.Join(m.CacheRoot, "logging", logName)
		initialTasks = append(initialTasks, DownloadTask{
			URL:   version.Logging.Client.File.URL,
			Path:  logPath,
			SHA1:  version.Logging.Client.File.SHA1,
			Size:  version.Logging.Client.File.Size,
			Label: "logging configuration",
		})
		if version.Logging.Client.Argument != "" {
			logConfigArgument = strings.ReplaceAll(version.Logging.Client.Argument, "${path}", logPath)
		}
	}

	progressFn(Progress{Phase: "download", Message: "Downloading Minecraft client and libraries", InstanceID: instanceID})
	if err := RunDownloads(ctx, m.HTTP, initialTasks, "download", instanceID, progressFn); err != nil {
		return LaunchCommand{}, err
	}

	for _, native := range nativeExtracts {
		if !verifySHA1(native.JarPath, "") {
			continue
		}
		if err := extractNatives(native.JarPath, nativesRoot, native.Exclude, native.OnlyShared); err != nil {
			// Legacy native extraction is required; new-style LWJGL natives can
			// still self-extract from classpath, so only fail for legacy natives.
			if !native.OnlyShared {
				return LaunchCommand{}, err
			}
			logFn(LogLine{Time: time.Now().UTC(), Stream: "launcher", Text: "Optional native pre-extraction skipped: " + err.Error(), InstanceID: instanceID})
		}
	}

	assetIndexID, err := m.DownloadAssets(ctx, version, gameDir, instanceID, progressFn)
	if err != nil {
		return LaunchCommand{}, err
	}
	if assetIndexID == "" {
		assetIndexID = version.AssetIndex.ID
		if assetIndexID == "" {
			assetIndexID = version.Assets
		}
		if assetIndexID == "" {
			assetIndexID = versionID
		}
	}

	classpath := append([]string{clientJar}, libraryClasspath...)
	classpathString := strings.Join(classpath, string(os.PathListSeparator))
	assetsRoot := m.assetsRoot()
	gameAssetsRoot := assetsRoot
	if version.AssetIndex.Virtual || version.AssetIndex.MapToResources {
		if version.AssetIndex.Virtual {
			gameAssetsRoot = filepath.Join(assetsRoot, "virtual", assetIndexID)
		} else {
			gameAssetsRoot = filepath.Join(gameDir, "resources")
		}
	}

	values := map[string]string{
		"auth_player_name":    sessionUsername(instance, gameDir),
		"version_name":        versionID,
		"game_directory":      gameDir,
		"assets_root":         assetsRoot,
		"assets_index_name":   assetIndexID,
		"auth_uuid":           sessionUUID(instance, gameDir),
		"auth_access_token":   sessionToken(instance, gameDir),
		"auth_session":        sessionToken(instance, gameDir),
		"user_type":           sessionUserType(instance, gameDir),
		"version_type":        version.Type,
		"clientid":            sessionClientID(instance, gameDir),
		"auth_xuid":           "",
		"user_properties":     "{}",
		"profile_properties":  "{}",
		"launcher_name":       "NorvaleLauncher",
		"launcher_version":    AppVersion,
		"natives_directory":   nativesRoot,
		"library_directory":   m.libraryRoot(),
		"classpath":           classpathString,
		"classpath_separator": string(os.PathListSeparator),
		"game_assets":         gameAssetsRoot,
		"user_name":           sessionUsername(instance, gameDir),
		"version":             versionID,
	}
	if version.Type == "" {
		values["version_type"] = "release"
	}

	var jvmArgs []Argument
	if version.Arguments != nil {
		jvmArgs = version.Arguments.JVM
	}
	jvm, err := buildJVMArgs(jvmArgs, version, values, classpathString, nativesRoot, logConfigArgument)
	if err != nil {
		return LaunchCommand{}, err
	}

	memoryJVM := []string{
		fmt.Sprintf("-Xmx%dM", clampRAM(instance.RAM)),
		"-Xms512M",
		"-Dfile.encoding=UTF-8",
		"-Dstdout.encoding=UTF-8",
		"-Dstderr.encoding=UTF-8",
	}
	// Avoid duplicate Xmx if a version template supplies one; Norvale's per-
	// instance setting should win, so remove version-provided memory flags.
	jvm = removeMemoryArgs(jvm)
	jvm = append(memoryJVM, jvm...)

	// Session selection is passed by Service in a launch envelope file only in
	// tests; production uses session arguments already embedded by Run.
	if err := ctx.Err(); err != nil {
		return LaunchCommand{}, err
	}

	command := LaunchCommand{
		Arguments: nil,
		Directory: gameDir,
		Classpath: classpathString,
		VersionID: versionID,
	}

	// Service.Run calls BuildLaunchCommandForSession with the actual session.
	// This prepare path is retained for cache warming and tests; it constructs
	// an offline command if no session was attached to ctx.
	session, _ := ctx.Value(sessionContextKey{}).(Session)
	if session.Username == "" {
		session = OfflineSession(instance.Name)
	}
	args, err := buildLaunchArguments(ctx, version, values, session, jvm, instanceID, logFn, m)
	if err != nil {
		return LaunchCommand{}, err
	}
	command.Arguments = args
	return command, nil
}

type sessionContextKey struct{}

func sessionUsername(instance Instance, gameDir string) string {
	_ = gameDir
	return instance.Name
}

func sessionUUID(instance Instance, gameDir string) string {
	_ = gameDir
	return OfflineUUID(instance.Name)
}

func sessionToken(instance Instance, gameDir string) string {
	_, _ = instance, gameDir
	return "offline"
}

func sessionUserType(instance Instance, gameDir string) string {
	_, _ = instance, gameDir
	return "offline"
}

func sessionClientID(instance Instance, gameDir string) string {
	_, _ = instance, gameDir
	return newUUID()
}

func buildJVMArgs(args []Argument, version *VersionJSON, values map[string]string, classpath, nativesRoot, logConfigArgument string) ([]string, error) {
	_ = version
	_ = classpath
	_ = nativesRoot
	if len(args) == 0 {
		args = []Argument{
			{Value: []string{"-Djava.library.path=${natives_directory}"}},
			{Value: []string{"-Dminecraft.launcher.brand=${launcher_name}"}},
			{Value: []string{"-Dminecraft.launcher.version=${launcher_version}"}},
			{Value: []string{"-cp", "${classpath}"}},
		}
	}
	var out []string
	for _, arg := range args {
		if !rulesAllow(arg.Rules) {
			continue
		}
		for _, value := range arg.Value {
			out = append(out, substitute(value, values))
		}
	}
	if !hasClasspathArg(out) {
		out = append(out, "-cp", values["classpath"])
	}
	if !hasArgPrefix(out, "-Djava.library.path=") {
		out = append(out, "-Djava.library.path="+nativesRoot)
	}
	if logConfigArgument != "" && !hasArgPrefix(out, "-Dlog4j.configurationFile=") && !hasArgPrefix(out, "-Dlog4j.configurationFile=") {
		out = append(out, logConfigArgument)
	}
	return out, nil
}

func buildLaunchArguments(ctx context.Context, version *VersionJSON, values map[string]string, session Session, jvm []string, instanceID string, logFn func(LogLine), minecraft *Minecraft) ([]string, error) {
	if values == nil {
		values = make(map[string]string)
	}
	values["auth_player_name"] = session.Username
	values["user_name"] = session.Username
	values["auth_uuid"] = session.UUID
	values["auth_access_token"] = session.AccessToken
	values["auth_session"] = session.AccessToken
	values["user_type"] = session.UserType
	if session.ClientToken != "" {
		values["clientid"] = session.ClientToken
	}

	var gameArgs []string
	if version.Arguments != nil && len(version.Arguments.Game) > 0 {
		for _, arg := range version.Arguments.Game {
			if !rulesAllow(arg.Rules) {
				continue
			}
			for _, value := range arg.Value {
				gameArgs = append(gameArgs, substitute(value, values))
			}
		}
	} else if version.MinecraftArguments != "" {
		for _, arg := range strings.Fields(version.MinecraftArguments) {
			gameArgs = append(gameArgs, substitute(arg, values))
		}
	} else {
		gameArgs = []string{
			"--username", session.Username,
			"--version", values["version_name"],
			"--gameDir", values["game_directory"],
			"--assetsDir", values["assets_root"],
			"--assetIndex", values["assets_index_name"],
			"--uuid", session.UUID,
			"--accessToken", session.AccessToken,
			"--userType", session.UserType,
			"--versionType", values["version_type"],
		}
	}

	var out []string
	if session.ElyBy {
		agentJar, err := minecraft.EnsureAuthlibInjector(ctx, instanceID, logFn)
		if err != nil {
			// Ely.by can still launch its cached account in offline/fallback mode
			// when authlib-injector cannot be obtained. Never block on the helper.
			if logFn != nil {
				logFn(LogLine{Time: time.Now().UTC(), Stream: "launcher", Text: "authlib-injector unavailable; launching without it", InstanceID: instanceID})
			}
		} else if agentJar != "" {
			out = append(out, "-javaagent:"+agentJar+"="+ElyByServerURL)
			out = append(out, "-Dauthlibinjector.side=client")
		}
	}
	out = append(out, jvm...)
	out = append(out, version.MainClass)
	out = append(out, gameArgs...)
	return out, nil
}

func removeMemoryArgs(args []string) []string {
	out := args[:0]
	for _, arg := range args {
		if strings.HasPrefix(arg, "-Xmx") || strings.HasPrefix(arg, "-Xms") {
			continue
		}
		out = append(out, arg)
	}
	return out
}

func hasClasspathArg(args []string) bool {
	for _, arg := range args {
		if arg == "-cp" || arg == "-classpath" || arg == "--class-path" {
			return true
		}
	}
	return false
}

func hasArgPrefix(args []string, prefix string) bool {
	for _, arg := range args {
		if strings.HasPrefix(arg, prefix) {
			return true
		}
	}
	return false
}

func (m *Minecraft) DownloadAssets(ctx context.Context, version *VersionJSON, gameDir, instanceID string, progressFn func(Progress)) (string, error) {
	if progressFn == nil {
		progressFn = func(Progress) {}
	}
	assetIndexID := version.AssetIndex.ID
	if assetIndexID == "" {
		assetIndexID = version.Assets
	}
	if assetIndexID == "" {
		assetIndexID = version.ID
	}
	if assetIndexID == "" {
		return assetIndexID, nil
	}
	safeIndexName := safeFileName(assetIndexID + ".json")
	indexPath := filepath.Join(m.assetsRoot(), "indexes", safeIndexName)
	if err := os.MkdirAll(filepath.Dir(indexPath), 0o755); err != nil {
		return "", err
	}

	if !verifySHA1(indexPath, version.AssetIndex.SHA1) {
		if version.AssetIndex.URL == "" {
			if verifySHA1(indexPath, "") {
				// Cached index, no remote refresh needed.
			} else {
				return "", fmt.Errorf("asset index %s has no download URL and no valid cache", assetIndexID)
			}
		} else {
			if err := downloadFile(ctx, m.HTTP, DownloadTask{
				URL:   version.AssetIndex.URL,
				Path:  indexPath,
				SHA1:  version.AssetIndex.SHA1,
				Size:  version.AssetIndex.Size,
				Label: "asset index",
			}); err != nil {
				return "", err
			}
		}
	}

	data, err := os.ReadFile(indexPath)
	if err != nil {
		return "", err
	}
	var assetIndex AssetIndexJSON
	if err := json.Unmarshal(data, &assetIndex); err != nil {
		return "", fmt.Errorf("invalid asset index %s: %w", assetIndexID, err)
	}
	if assetIndex.Objects == nil {
		assetIndex.Objects = map[string]AssetObject{}
	}

	tasks := make([]DownloadTask, 0, len(assetIndex.Objects))
	for name, object := range assetIndex.Objects {
		hash := strings.ToLower(strings.TrimSpace(object.Hash))
		if len(hash) != 40 {
			return "", fmt.Errorf("asset %s has invalid SHA-1", name)
		}
		for _, c := range hash {
			if !strings.ContainsRune("0123456789abcdef", c) {
				return "", fmt.Errorf("asset %s has invalid SHA-1", name)
			}
		}
		objectRoot := filepath.Join(m.assetsRoot(), "objects", hash[:2])
		if err := os.MkdirAll(objectRoot, 0o755); err != nil {
			return "", err
		}
		dest := filepath.Join(objectRoot, hash)
		tasks = append(tasks, DownloadTask{
			URL:   AssetsDownloadURL + "/" + hash[:2] + "/" + hash,
			Path:  dest,
			SHA1:  hash,
			Size:  object.Size,
			Label: "asset " + name,
		})
	}
	progressFn(Progress{Phase: "assets", Message: "Downloading assets", Current: 0, Total: len(tasks), InstanceID: instanceID})
	if err := RunDownloadsWithWorkers(ctx, m.HTTP, tasks, "assets", instanceID, progressFn, m.DownloadWorkers); err != nil {
		return "", err
	}

	// Support legacy virtual/resource-pack style asset indexes in addition to
	// modern object-only indexes.
	if assetIndex.Virtual || version.AssetIndex.Virtual || assetIndex.MapToResources || version.AssetIndex.MapToResources {
		var destinationRoot string
		if assetIndex.MapToResources || version.AssetIndex.MapToResources {
			destinationRoot = filepath.Join(gameDir, "resources")
		} else {
			destinationRoot = filepath.Join(m.assetsRoot(), "virtual", assetIndexID)
		}
		for name, object := range assetIndex.Objects {
			hash := strings.ToLower(object.Hash)
			if len(hash) != 40 {
				continue
			}
			source := filepath.Join(m.assetsRoot(), "objects", hash[:2], hash)
			target, err := safeJoin(destinationRoot, name)
			if err != nil {
				return "", err
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return "", err
			}
			if verifySHA1(target, hash) {
				continue
			}
			input, err := os.Open(source)
			if err != nil {
				return "", err
			}
			output, err := os.Create(target)
			if err != nil {
				input.Close()
				return "", err
			}
			_, copyErr := io.Copy(output, input)
			closeErr := output.Close()
			input.Close()
			if copyErr != nil {
				return "", copyErr
			}
			if closeErr != nil {
				return "", closeErr
			}
		}
	}
	return assetIndexID, nil
}

func (m *Minecraft) Run(ctx context.Context, instance Instance, gameDir string, session Session, instanceID string, progressFn func(Progress), logFn func(LogLine)) error {
	if progressFn == nil {
		progressFn = func(Progress) {}
	}
	if logFn == nil {
		logFn = func(LogLine) {}
	}

	// Reuse prepare's cache warming but rebuild session-aware arguments. To keep
	// one code path, session is attached to context.
	prepareCtx := context.WithValue(ctx, sessionContextKey{}, session)
	prepared, err := m.prepare(prepareCtx, instance, gameDir, instanceID, progressFn, logFn)
	if err != nil {
		return err
	}
	javaPath, err := EnsureJavaWithPreferred(ctx, m.CacheRoot, m.requiredJavaMajor(instance.Version), instanceID, progressFn, m.JavaPath)
	if err != nil {
		return err
	}
	prepared.JavaPath = javaPath

	// Rebuild only session placeholders if prepare used offline placeholders.
	// prepare receives session through ctx above, so arguments are complete.
	progressFn(Progress{Phase: "launch", Message: "Starting Minecraft", Percent: 100, InstanceID: instanceID})
	logFn(LogLine{Time: time.Now().UTC(), Stream: "launcher", Text: "Starting Minecraft", InstanceID: instanceID})

	cmd := exec.CommandContext(ctx, javaPath, prepared.Arguments...)
	cmd.Dir = prepared.Directory
	cmd.Env = os.Environ()
	// Keep OS-native library lookup in sync with -Djava.library.path.
	if runtime.GOOS == "windows" {
		cmd.Env = append(cmd.Env, "PATH="+filepath.Join(filepath.Dir(javaPath), "..", "bin")+";"+os.Getenv("PATH"))
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}

	var wg sync.WaitGroup
	scan := func(reader io.Reader, stream string) {
		defer wg.Done()
		scanner := bufio.NewScanner(reader)
		scanner.Buffer(make([]byte, 64*1024), 1024*1024)
		for scanner.Scan() {
			logFn(LogLine{Time: time.Now().UTC(), Stream: stream, Text: scanner.Text(), InstanceID: instanceID})
		}
		if scanErr := scanner.Err(); scanErr != nil && ctx.Err() == nil {
			logFn(LogLine{Time: time.Now().UTC(), Stream: "launcher", Text: "Log stream error: " + scanErr.Error(), InstanceID: instanceID})
		}
	}
	wg.Add(2)
	go scan(stdout, "stdout")
	go scan(stderr, "stderr")

	waitErr := cmd.Wait()
	wg.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if waitErr != nil {
		return fmt.Errorf("Minecraft exited with error: %w", waitErr)
	}
	return nil
}

func (m *Minecraft) requiredJavaMajor(versionID string) int {
	cachePath := m.versionCachePath(versionID)
	if data, err := os.ReadFile(cachePath); err == nil {
		var version VersionJSON
		if json.Unmarshal(data, &version) == nil && version.JavaVersion.MajorVersion > 0 {
			return version.JavaVersion.MajorVersion
		}
	}
	return inferJavaMajor(versionID)
}

type authlibInjectorLatest struct {
	DownloadURL string `json:"download_url"`
	DownloadUrl string `json:"downloadUrl"`
	Checksums   struct {
		SHA256 string `json:"sha256"`
	} `json:"checksums"`
}

func (m *Minecraft) EnsureAuthlibInjector(ctx context.Context, instanceID string, logFn func(LogLine)) (string, error) {
	_ = instanceID
	_ = logFn
	toolsRoot := filepath.Join(m.CacheRoot, "tools")
	jarPath := filepath.Join(toolsRoot, "authlib-injector.jar")
	if validZipFile(jarPath) {
		return jarPath, nil
	}
	if err := os.MkdirAll(toolsRoot, 0o755); err != nil {
		return "", err
	}

	// authlib-injector is optional for offline fallback. Bound only its helper
	// download so an offline Ely.by launch cannot wait on a long HTTP timeout.
	helperCtx, cancelHelper := context.WithTimeout(ctx, 12*time.Second)
	defer cancelHelper()
	ctx = helperCtx

	downloadURL := ""
	if data, err := fetchURL(ctx, m.HTTP, AuthlibInjectorRepo+"/artifact/latest.json", 1<<20); err == nil {
		var latest authlibInjectorLatest
		if json.Unmarshal(data, &latest) == nil {
			downloadURL = latest.DownloadURL
			if downloadURL == "" {
				downloadURL = latest.DownloadUrl
			}
		}
	} else if ctx.Err() != nil {
		if validZipFile(jarPath) {
			return jarPath, nil
		}
		return "", ctx.Err()
	}
	if downloadURL == "" {
		downloadURL = AuthlibInjectorRepo + "/artifact/authlib-injector-latest.jar"
	}
	if err := downloadFile(ctx, m.HTTP, DownloadTask{URL: downloadURL, Path: jarPath, Label: "authlib-injector"}); err != nil {
		if validZipFile(jarPath) {
			return jarPath, nil
		}
		return "", err
	}
	if !validZipFile(jarPath) {
		return "", fmt.Errorf("downloaded authlib-injector is not a valid JAR")
	}
	return jarPath, nil
}

func validZipFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() || info.Size() == 0 {
		return false
	}
	zr, err := zip.OpenReader(path)
	if err != nil {
		return false
	}
	_ = zr.Close()
	return true
}
