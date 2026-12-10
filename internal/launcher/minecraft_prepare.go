package launcher

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func (m *Minecraft) prepare(ctx context.Context, instance Instance, gameDir string, instanceID string, progressFn func(Progress), logFn func(LogLine)) (LaunchCommand, error) {
	if progressFn == nil {
		progressFn = func(Progress) {}
	}
	if logFn == nil {
		logFn = func(LogLine) {}
	}

	version, err := m.LoadVersionForInstance(ctx, instance)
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
	if err := os.RemoveAll(nativesRoot); err != nil {
		return LaunchCommand{}, err
	}
	if err := os.MkdirAll(nativesRoot, 0o755); err != nil {
		return LaunchCommand{}, err
	}

	libraryTasks, libraryClasspath, nativeExtracts, err := LibraryTasks(m.libraryRoot(), version.Libraries, nativesRoot)
	if err != nil {
		return LaunchCommand{}, err
	}
	initialTasks := make([]DownloadTask, 0, len(libraryTasks)+2)
	initialTasks = append(initialTasks, libraryTasks...)

	clientJar := m.versionJarPath(instance.Version)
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
	if err := RunDownloadsWithWorkers(ctx, m.HTTP, initialTasks, "download", instanceID, progressFn, m.DownloadWorkers); err != nil {
		return LaunchCommand{}, err
	}

	for _, native := range nativeExtracts {
		if !verifySHA1(native.JarPath, "") {
			continue
		}
		if err := extractNatives(native.JarPath, nativesRoot, native.Exclude, native.OnlyShared); err != nil {
			if !native.OnlyShared {
				return LaunchCommand{}, err
			}
			logFn(LogLine{Time: time.Now().UTC(), Stream: "launcher", Text: "Optional native pre-extraction skipped", InstanceID: instanceID})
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

	session, _ := ctx.Value(sessionContextKey{}).(Session)
	if session.Username == "" {
		session = OfflineSession(instance.Name)
	}
	if session.UUID == "" {
		session.UUID = OfflineUUID(session.Username)
	}
	if session.AccessToken == "" {
		session.AccessToken = "offline"
	}
	if session.UserType == "" {
		session.UserType = "offline"
	}
	if session.ClientToken == "" {
		session.ClientToken = newUUID()
	}

	values := map[string]string{
		"auth_player_name":    session.Username,
		"version_name":        versionID,
		"game_directory":      gameDir,
		"assets_root":         assetsRoot,
		"assets_index_name":   assetIndexID,
		"auth_uuid":           session.UUID,
		"auth_access_token":   session.AccessToken,
		"auth_session":        session.AccessToken,
		"user_type":           session.UserType,
		"version_type":        version.Type,
		"clientid":            session.ClientToken,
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
		"user_name":           session.Username,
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
		"-Dorg.lwjgl.librarypath=" + nativesRoot,
		"-Dfile.encoding=UTF-8",
		"-Dstdout.encoding=UTF-8",
		"-Dstderr.encoding=UTF-8",
	}
	jvm = removeMemoryArgs(jvm)
	jvm = append(memoryJVM, jvm...)

	if err := ctx.Err(); err != nil {
		return LaunchCommand{}, err
	}

	args, err := buildLaunchArguments(ctx, version, values, session, jvm, instanceID, logFn, m)
	if err != nil {
		return LaunchCommand{}, err
	}
	return LaunchCommand{
		Arguments: args,
		Directory: gameDir,
		Classpath: classpathString,
		VersionID: versionID,
	}, nil
}
