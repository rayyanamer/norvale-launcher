package launcher

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

var javaVersionPattern = regexp.MustCompile(`version "([^"]+)"`)

func ParseJavaMajor(output string) int {
	match := javaVersionPattern.FindStringSubmatch(output)
	if len(match) < 2 {
		// Fallback for `openjdk 17.0.1`, `java 21`, and similar output.
		fields := strings.Fields(output)
		for _, field := range fields {
			field = strings.Trim(field, `"`)
			if major := parseVersionNumber(field); major > 0 {
				return major
			}
		}
		return 0
	}
	return parseVersionNumber(match[1])
}

func parseVersionNumber(version string) int {
	version = strings.TrimSpace(version)
	if version == "" {
		return 0
	}
	if strings.HasPrefix(version, "1.") {
		parts := strings.Split(version[2:], ".")
		if len(parts) > 0 {
			if n, err := strconv.Atoi(trimNumericSuffix(parts[0])); err == nil {
				return n
			}
		}
	}
	parts := strings.FieldsFunc(version, func(r rune) bool { return r == '.' || r == '-' || r == '+' || r == '_' })
	if len(parts) == 0 {
		return 0
	}
	n, err := strconv.Atoi(trimNumericSuffix(parts[0]))
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

func trimNumericSuffix(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < '0' || r > '9' {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}

func JavaSatisfies(actual, required int) bool {
	if required <= 0 {
		required = 17
	}
	if actual <= 0 {
		return false
	}
	if actual == required {
		return true
	}
	if required <= 8 {
		return actual == required
	}
	return actual > required
}

func checkJava(ctx context.Context, javaPath string, required int) bool {
	if javaPath == "" {
		return false
	}
	if info, err := os.Stat(javaPath); err != nil || info.IsDir() {
		return false
	}
	cmd := exec.CommandContext(ctx, javaPath, "-version")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return false
	}
	return JavaSatisfies(ParseJavaMajor(string(out)), required)
}

func findSystemJava(ctx context.Context, required int, preferred string) (string, bool) {
	if preferred = strings.TrimSpace(preferred); preferred != "" && checkJava(ctx, preferred, required) {
		return preferred, true
	}
	if configured := strings.TrimSpace(os.Getenv("NORVALE_JAVA")); configured != "" && checkJava(ctx, configured, required) {
		return configured, true
	}
	if javaHome := strings.TrimSpace(os.Getenv("JAVA_HOME")); javaHome != "" {
		candidate := filepath.Join(javaHome, "bin", javaBinaryName())
		if checkJava(ctx, candidate, required) {
			return candidate, true
		}
	}
	if path, err := exec.LookPath(javaBinaryName()); err == nil && checkJava(ctx, path, required) {
		return path, true
	}
	return "", false
}

func javaBinaryName() string {
	if runtime.GOOS == "windows" {
		return "java.exe"
	}
	return "java"
}

func EnsureJava(ctx context.Context, cacheDir string, required int, instanceID string, emit func(Progress)) (string, error) {
	return EnsureJavaWithPreferred(ctx, cacheDir, required, instanceID, emit, "")
}

func EnsureJavaWithPreferred(ctx context.Context, cacheDir string, required int, instanceID string, emit func(Progress), preferred string) (string, error) {
	if required <= 0 {
		required = 17
	}
	if emit == nil {
		emit = func(Progress) {}
	}
	progress := func(phase, message string, current, total int, percent float64) {
		emit(Progress{Phase: phase, Message: message, Current: current, Total: total, Percent: percent, InstanceID: instanceID})
	}
	if javaPath, ok := findSystemJava(ctx, required, preferred); ok {
		progress("java", "Using compatible Java runtime", 1, 1, 100)
		return javaPath, nil
	}

	javaRoot := filepath.Join(cacheDir, "java", strconv.Itoa(required))
	if cached, err := findJavaBinary(javaRoot); err == nil && checkJava(ctx, cached, required) {
		progress("java", "Using cached portable Java runtime", 1, 1, 100)
		return cached, nil
	}

	if err := ctx.Err(); err != nil {
		return "", err
	}
	progress("java", fmt.Sprintf("Downloading portable Java %d runtime", required), 0, 1, 0)
	javaPath, err := downloadPortableJava(ctx, cacheDir, required)
	if err != nil {
		// Last chance: a partially verified cached runtime may still work.
		if cached, findErr := findJavaBinary(javaRoot); findErr == nil && checkJava(ctx, cached, required) {
			progress("java", "Using cached portable Java runtime", 1, 1, 100)
			return cached, nil
		}
		return "", err
	}
	progress("java", "Using downloaded portable Java runtime", 1, 1, 100)
	return javaPath, nil
}

type adoptiumPackage struct {
	Name     string `json:"name"`
	Link     string `json:"link"`
	Checksum string `json:"checksum"`
}

type adoptiumBinary struct {
	Package adoptiumPackage `json:"package"`
}

type adoptiumRelease struct {
	Binaries []adoptiumBinary `json:"binaries"`
}

func adoptiumOS() string {
	switch runtime.GOOS {
	case "windows":
		return "windows"
	case "darwin":
		return "mac"
	default:
		return "linux"
	}
}

func adoptiumArch() string {
	switch runtime.GOARCH {
	case "arm64":
		return "aarch64"
	case "386":
		return "x86"
	default:
		return "x64"
	}
}

func adoptiumReleaseURL(major int, imageType string) string {
	query := url.Values{}
	query.Set("architecture", adoptiumArch())
	query.Set("image_type", imageType)
	query.Set("os", adoptiumOS())
	query.Set("vendor", "eclipse")
	query.Set("heap_size", "normal")
	query.Set("project", "jdk")
	query.Set("release_type", "ga")
	return fmt.Sprintf("https://api.adoptium.net/v3/assets/latest/%d/hotspot?%s", major, query.Encode())
}

func downloadPortableJava(ctx context.Context, cacheDir string, major int) (string, error) {
	javaRoot := filepath.Join(cacheDir, "java")
	if err := os.MkdirAll(javaRoot, 0o755); err != nil {
		return "", err
	}

	var pkg adoptiumPackage
	for _, imageType := range []string{"jre", "jdk"} {
		requestURL := adoptiumReleaseURL(major, imageType)
		data, err := fetchURL(ctx, defaultHTTPClient(), requestURL, 8<<20)
		if err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "", fmt.Errorf("could not find portable Java %d: %w", major, err)
		}
		var releases []adoptiumRelease
		if err := json.Unmarshal(data, &releases); err != nil {
			return "", fmt.Errorf("invalid Adoptium response: %w", err)
		}
		for _, release := range releases {
			for _, binary := range release.Binaries {
				if binary.Package.Link != "" {
					pkg = binary.Package
					break
				}
			}
			if pkg.Link != "" {
				break
			}
		}
		if pkg.Link != "" {
			break
		}
	}
	if pkg.Link == "" {
		return "", fmt.Errorf("no portable Java %d runtime for %s/%s", major, adoptiumOS(), adoptiumArch())
	}

	archiveExt := ".tar.gz"
	if runtime.GOOS == "windows" || strings.HasSuffix(strings.ToLower(pkg.Link), ".zip") {
		archiveExt = ".zip"
	}
	tmp, err := os.CreateTemp(javaRoot, ".norvale-java-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return "", err
	}
	defer os.Remove(tmpName)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pkg.Link, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := defaultHTTPClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("portable Java download returned HTTP %s", resp.Status)
	}
	out, err := os.Create(tmpName)
	if err != nil {
		return "", err
	}
	_, copyErr := io.Copy(out, resp.Body)
	closeErr := out.Close()
	if copyErr != nil {
		return "", copyErr
	}
	if closeErr != nil {
		return "", closeErr
	}

	if pkg.Checksum != "" {
		actual, err := SHA256File(tmpName)
		if err != nil {
			return "", err
		}
		if !strings.EqualFold(actual, strings.TrimSpace(pkg.Checksum)) {
			return "", fmt.Errorf("portable Java checksum mismatch")
		}
	}

	extractRoot := filepath.Join(javaRoot, strconv.Itoa(major))
	// Extract into a temporary sibling, then replace a stale cache atomically
	// enough for an offline launcher; a failed extraction never removes a valid
	// runtime before verification.
	extractTmp, err := os.MkdirTemp(javaRoot, ".norvale-java-extract-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(extractTmp)
	if archiveExt == ".zip" {
		err = extractZip(tmpName, extractTmp)
	} else {
		err = extractTarGz(tmpName, extractTmp)
	}
	if err != nil {
		return "", err
	}
	if _, err := findJavaBinary(extractTmp); err != nil {
		return "", err
	}

	if err := os.RemoveAll(extractRoot); err != nil {
		return "", err
	}
	if err := os.Rename(extractTmp, extractRoot); err != nil {
		return "", err
	}
	javaPath, err := findJavaBinary(extractRoot)
	if err != nil {
		return "", err
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(javaPath, 0o755)
	}
	if !checkJava(ctx, javaPath, major) {
		return "", fmt.Errorf("downloaded Java runtime did not report version %d", major)
	}
	return javaPath, nil
}

func inferJavaMajor(versionID string) int {
	// Fallback for very old cached manifests without javaVersion. Release IDs
	// such as 1.8.9, 1.12.2, 1.16.5, 1.17.1, 1.18.2 and 1.20.4 are recognised.
	id := strings.TrimPrefix(versionID, "v")
	parts := strings.Split(id, ".")
	if len(parts) < 2 || parts[0] != "1" {
		if n, err := strconv.Atoi(parts[0]); err == nil && n >= 17 {
			return 17
		}
		return 17
	}
	minor, err := strconv.Atoi(parts[1])
	if err != nil {
		return 8
	}
	switch {
	case minor <= 16:
		return 8
	case minor == 17:
		return 16
	case minor <= 19:
		return 17
	case minor == 20 && len(parts) > 2:
		patch, _ := strconv.Atoi(parts[2])
		if patch >= 5 {
			return 21
		}
		return 17
	case minor == 20:
		return 17
	case minor >= 21:
		return 21
	default:
		return 17
	}
}
