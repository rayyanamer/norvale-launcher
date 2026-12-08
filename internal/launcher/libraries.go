package launcher

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

type RuleOS struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Arch    string `json:"arch"`
}

type Rule struct {
	Action   string          `json:"action"`
	OS       *RuleOS         `json:"os"`
	Features map[string]bool `json:"features"`
}

type Artifact struct {
	Path string `json:"path"`
	SHA1 string `json:"sha1"`
	Size int64  `json:"size"`
	URL  string `json:"url"`
}

type LibraryDownloads struct {
	Artifact    *Artifact           `json:"artifact"`
	Classifiers map[string]Artifact `json:"classifiers"`
}

type LibraryExtract struct {
	Exclude []string `json:"exclude"`
}

type Library struct {
	Name      string            `json:"name"`
	Downloads LibraryDownloads  `json:"downloads"`
	Natives   map[string]string `json:"natives"`
	Extract   LibraryExtract    `json:"extract"`
	Rules     []Rule            `json:"rules"`
	URL       string            `json:"url"`
}

type NativeExtract struct {
	JarPath    string
	Exclude    []string
	OnlyShared bool
}

func currentMojangOS() string {
	switch runtime.GOOS {
	case "windows":
		return "windows"
	case "darwin":
		return "osx"
	default:
		return "linux"
	}
}

func currentRuleArch() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x86_64"
	case "arm64":
		return "aarch64"
	case "386":
		return "x86"
	case "arm":
		return "arm"
	default:
		return runtime.GOARCH
	}
}

func currentOSVersion() string {
	// Version-specific OS rules are rare. An empty host version only matches
	// rules without a version expression; Mojang's current manifests rely on OS
	// name rather than kernel version.
	return ""
}

func matchRule(rule Rule) bool {
	if rule.OS != nil {
		if rule.OS.Name != "" && !strings.EqualFold(rule.OS.Name, currentMojangOS()) {
			return false
		}
		if rule.OS.Arch != "" {
			arch := strings.ToLower(rule.OS.Arch)
			actual := currentRuleArch()
			if arch == "x86_64" && actual == "x86_64" {
			} else if arch == "aarch64" && actual == "aarch64" {
			} else if arch != actual {
				return false
			}
		}
		if rule.OS.Version != "" {
			re, err := regexp.Compile(rule.OS.Version)
			if err != nil || !re.MatchString(currentOSVersion()) {
				return false
			}
		}
	}
	for feature, wanted := range rule.Features {
		// We don't request optional launcher features. Rules requiring a feature
		// don't match; explicitly-disabled feature rules do.
		if wanted {
			return false
		}
		_ = feature
	}
	return true
}

func rulesAllow(rules []Rule) bool {
	if len(rules) == 0 {
		return true
	}
	allowed := false
	for _, rule := range rules {
		if !matchRule(rule) {
			continue
		}
		allowed = strings.EqualFold(rule.Action, "allow")
	}
	return allowed
}

func MavenArtifactPath(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("empty Maven coordinate")
	}
	// Mojang occasionally marks an extension with @. Java libraries here are jars.
	coordinate := name
	if at := strings.Index(coordinate, "@"); at >= 0 {
		coordinate = coordinate[:at]
	}
	parts := strings.Split(coordinate, ":")
	if len(parts) < 3 || len(parts) > 4 {
		return "", fmt.Errorf("invalid Maven coordinate %q", name)
	}
	group, artifact, version := parts[0], parts[1], parts[2]
	classifier := ""
	if len(parts) == 4 {
		classifier = parts[3]
	}
	if group == "" || artifact == "" || version == "" {
		return "", fmt.Errorf("invalid Maven coordinate %q", name)
	}
	fileName := artifact + "-" + version
	if classifier != "" {
		fileName += "-" + classifier
	}
	fileName += ".jar"
	path := strings.ReplaceAll(group, ".", "/") + "/" + artifact + "/" + version + "/" + fileName
	return path, nil
}

func nativeClassifier(classifier string) string {
	classifier = strings.ReplaceAll(classifier, "${arch}", "64")
	// LWJGL 3 uses separate ARM64 classifiers on some releases.
	if runtime.GOARCH == "arm64" && runtime.GOOS == "windows" && classifier == "natives-windows" {
		classifier = "natives-windows-arm64"
	}
	return classifier
}

func libraryArtifactURL(baseURL, path string) string {
	if baseURL == "" {
		baseURL = "https://libraries.minecraft.net/"
	}
	if !strings.HasSuffix(baseURL, "/") {
		baseURL += "/"
	}
	return baseURL + path
}

func isNativeLibrary(lib Library, classifier string) bool {
	lowerName := strings.ToLower(lib.Name)
	return strings.Contains(lowerName, "natives") || (classifier != "" && strings.Contains(lowerName, classifier)) || len(lib.Natives) > 0
}

func LibraryTasks(libraryRoot string, libraries []Library, nativesRoot string) ([]DownloadTask, []string, []NativeExtract, error) {
	var tasks []DownloadTask
	var classpath []string
	var nativeExtracts []NativeExtract

	for _, lib := range libraries {
		if !rulesAllow(lib.Rules) {
			continue
		}
		if lib.Name == "" && lib.Downloads.Artifact == nil {
			continue
		}

		artifact := lib.Downloads.Artifact
		artifactPath := ""
		artifactSHA1 := ""
		artifactSize := int64(0)
		artifactURL := ""
		if artifact != nil {
			artifactPath = artifact.Path
			artifactSHA1 = artifact.SHA1
			artifactSize = artifact.Size
			artifactURL = artifact.URL
		}
		if artifactPath == "" && lib.Name != "" {
			mavenPath, err := MavenArtifactPath(lib.Name)
			if err != nil {
				// A library with no artifact and an invalid coordinate cannot be
				// resolved; report it rather than silently producing a broken launch.
				return nil, nil, nil, err
			}
			artifactPath = mavenPath
		}
		if artifactPath != "" {
			dest, err := safeJoin(libraryRoot, artifactPath)
			if err != nil {
				return nil, nil, nil, err
			}
			if artifactURL == "" {
				artifactURL = libraryArtifactURL(lib.URL, artifactPath)
			}
			tasks = append(tasks, DownloadTask{
				URL:   artifactURL,
				Path:  dest,
				SHA1:  artifactSHA1,
				Size:  artifactSize,
				Label: "library " + lib.Name,
			})
			classpath = append(classpath, dest)

			if isNativeLibrary(lib, "") {
				nativeExtracts = append(nativeExtracts, NativeExtract{JarPath: dest, Exclude: lib.Extract.Exclude, OnlyShared: true})
			}
		}

		// Legacy LWJGL/Mojang natives: choose one classifier per operating system.
		classifierName, hasNatives := lib.Natives[currentMojangOS()]
		if !hasNatives && runtime.GOOS == "darwin" {
			classifierName, hasNatives = lib.Natives["osx"]
		}
		if !hasNatives || classifierName == "" {
			continue
		}
		classifierName = nativeClassifier(classifierName)
		var nativeArtifact *Artifact
		if lib.Downloads.Classifiers != nil {
			if value, ok := lib.Downloads.Classifiers[classifierName]; ok {
				nativeArtifact = &value
			}
		}
		if nativeArtifact == nil {
			continue
		}
		nativePath := nativeArtifact.Path
		if nativePath == "" && lib.Name != "" {
			coordinate := lib.Name
			if strings.Count(coordinate, ":") < 3 {
				coordinate += ":" + classifierName
			}
			if mavenNative, err := MavenArtifactPath(coordinate); err == nil {
				nativePath = mavenNative
			}
		}
		if nativePath == "" {
			continue
		}
		nativeDest, err := safeJoin(libraryRoot, nativePath)
		if err != nil {
			return nil, nil, nil, err
		}
		nativeURL := nativeArtifact.URL
		if nativeURL == "" {
			nativeURL = libraryArtifactURL(lib.URL, nativePath)
		}
		tasks = append(tasks, DownloadTask{
			URL:   nativeURL,
			Path:  nativeDest,
			SHA1:  nativeArtifact.SHA1,
			Size:  nativeArtifact.Size,
			Label: "natives " + lib.Name,
		})
		nativeExtracts = append(nativeExtracts, NativeExtract{JarPath: nativeDest, Exclude: lib.Extract.Exclude, OnlyShared: false})
	}

	_ = nativesRoot
	return tasks, classpath, nativeExtracts, nil
}

func extractNatives(jarPath, dest string, exclude []string, onlyShared bool) error {
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	zr, err := zip.OpenReader(jarPath)
	if err != nil {
		return err
	}
	defer zr.Close()

	for _, file := range zr.File {
		name := strings.TrimPrefix(file.Name, "./")
		if name == "" || strings.HasSuffix(name, "/") {
			continue
		}
		if strings.HasPrefix(strings.ToLower(name), "meta-inf/") || strings.EqualFold(name, "META-INF") {
			continue
		}
		skip := false
		for _, prefix := range exclude {
			if prefix != "" && strings.HasPrefix(name, prefix) {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		if onlyShared && !isSharedLibrary(name) {
			continue
		}
		// Legacy native jars contain noise; only extract data/shared-library
		// payloads, never class files or checksum metadata.
		if !onlyShared {
			lower := strings.ToLower(name)
			if strings.HasSuffix(lower, ".class") || strings.HasSuffix(lower, ".sha1") || strings.HasSuffix(lower, ".md5") || strings.HasSuffix(lower, ".git") {
				continue
			}
		}

		targetName := name
		if onlyShared {
			targetName = filepath.Base(name)
		}
		target, err := safeJoin(dest, targetName)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		in, err := file.Open()
		if err != nil {
			return err
		}
		out, err := os.Create(target)
		if err != nil {
			in.Close()
			return err
		}
		_, copyErr := io.Copy(out, in)
		closeErr := out.Close()
		in.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		if runtime.GOOS != "windows" && isSharedLibrary(target) {
			_ = os.Chmod(target, 0o755)
		}
	}
	return nil
}

func isSharedLibrary(name string) bool {
	lower := strings.ToLower(name)
	base := strings.ToLower(filepath.Base(name))
	switch runtime.GOOS {
	case "windows":
		return strings.HasSuffix(base, ".dll")
	case "darwin":
		return strings.HasSuffix(base, ".dylib") || strings.HasSuffix(base, ".jnilib")
	default:
		return strings.HasSuffix(base, ".so") || strings.Contains(base, ".so.") || strings.HasSuffix(lower, ".so")
	}
}
