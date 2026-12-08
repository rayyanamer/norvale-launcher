package launcher

import (
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

func stringsTrim(s string) string { return strings.TrimSpace(s) }

func newUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand.Read on supported platforms does not fail in normal operation.
		// Fall back to a non-secret unique-looking value rather than panicking.
		sum := sha1.Sum([]byte(fmt.Sprintf("%p-%d", &b, os.Getpid())))
		copy(b[:], sum[:16])
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return formatUUIDBytes(b[:])
}

func newRandomToken() string {
	var b [24]byte
	if _, err := rand.Read(b[:]); err != nil {
		return newUUID() + newUUID()
	}
	return hex.EncodeToString(b[:])
}

// OfflineUUID returns the deterministic Java Edition offline UUID. Java's
// UUID.nameUUIDFromBytes(("OfflinePlayer:" + name).getBytes(UTF_8)) is MD5,
// with RFC 4122 version 3 and variant bits set.
func OfflineUUID(username string) string {
	sum := md5.Sum([]byte("OfflinePlayer:" + username))
	sum[6] = (sum[6] & 0x0f) | 0x30
	sum[8] = (sum[8] & 0x3f) | 0x80
	return formatUUIDBytes(sum[:])
}

func formatUUIDBytes(b []byte) string {
	if len(b) < 16 {
		return ""
	}
	var out [36]byte
	j := 0
	for i := 0; i < 16; i++ {
		if i == 4 || i == 6 || i == 8 || i == 10 {
			out[j] = '-'
			j++
		}
		const hexdigits = "0123456789abcdef"
		out[j] = hexdigits[b[i]>>4]
		j++
		out[j] = hexdigits[b[i]&0x0f]
		j++
	}
	return string(out[:])
}

func NormalizeUUID(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	compact := strings.ReplaceAll(value, "-", "")
	if len(compact) != 32 {
		return value
	}
	for _, r := range compact {
		if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return value
		}
	}
	return strings.ToLower(compact[0:8] + "-" + compact[8:12] + "-" + compact[12:16] + "-" + compact[16:20] + "-" + compact[20:32])
}

func SHA1File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha1.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func SHA256File(path string) (string, error) {
	// SHA-256 is used by some portable-runtime providers. Keep it separate from
	// Minecraft's SHA-1 verification so callers cannot accidentally confuse them.
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func verifySHA1(path, expected string) bool {
	expected = strings.ToLower(strings.TrimSpace(expected))
	if expected == "" {
		info, err := os.Stat(path)
		return err == nil && !info.IsDir() && info.Size() > 0
	}
	actual, err := SHA1File(path)
	return err == nil && strings.EqualFold(actual, expected)
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".norvale-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		return err
	}
	// Windows cannot rename over an existing file. Remove only after the new
	// temporary file has been fully written and synced.
	if _, err := os.Stat(path); err == nil {
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	return os.Rename(tmpName, path)
}

func safeSlug(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	lastDash := false
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastDash = false
			continue
		}
		if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		slug = "instance"
	}
	if len(slug) > 48 {
		slug = slug[:48]
	}
	return slug
}

func safeJoin(root, name string) (string, error) {
	if name == "" || strings.ContainsRune(name, '\x00') {
		return "", fmt.Errorf("empty or invalid path")
	}
	cleanRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}

	// Mojang and Maven paths use forward slashes. Reject rooted, Windows-volume,
	// and traversal paths in either slash form, independent of host OS.
	slashName := strings.ReplaceAll(name, "\\", "/")
	hasWindowsVolume := len(slashName) >= 2 && slashName[1] == ':' &&
		((slashName[0] >= 'a' && slashName[0] <= 'z') || (slashName[0] >= 'A' && slashName[0] <= 'Z'))
	if filepath.IsAbs(name) || filepath.IsAbs(slashName) || strings.HasPrefix(slashName, "/") || hasWindowsVolume {
		return "", fmt.Errorf("unsafe path %q", name)
	}
	for _, part := range strings.Split(slashName, "/") {
		if part == ".." {
			return "", fmt.Errorf("unsafe path %q", name)
		}
	}

	target, err := filepath.Abs(filepath.Join(cleanRoot, filepath.FromSlash(slashName)))
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(cleanRoot, target)
	if err != nil {
		return "", err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("unsafe path %q", name)
	}
	return target, nil
}

func safeFileName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	if name == "." || name == ".." || name == "" {
		return "file"
	}
	return name
}

func validAccountType(value string) bool {
	return value == AccountOffline || value == AccountElyBy
}

func validateInstanceName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("instance name is required")
	}
	if len([]rune(name)) > 64 {
		return "", fmt.Errorf("instance name must be 64 characters or shorter")
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("instance name contains invalid characters")
		}
	}
	return name, nil
}

func validateUsername(username string) (string, error) {
	username = strings.TrimSpace(username)
	if username == "" {
		return "", fmt.Errorf("username is required")
	}
	if len([]rune(username)) > 32 {
		return "", fmt.Errorf("username must be 32 characters or shorter")
	}
	for _, r := range username {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", fmt.Errorf("username cannot contain spaces or control characters")
		}
	}
	return username, nil
}

func clampRAM(ram int) int {
	if ram <= 0 {
		return 2048
	}
	if ram < 512 {
		return 512
	}
	if ram > 32768 {
		return 32768
	}
	return ram
}

var placeholderPattern = regexp.MustCompile(`\$\{[A-Za-z0-9_.-]+\}`)

func substitute(arg string, values map[string]string) string {
	return placeholderPattern.ReplaceAllStringFunc(arg, func(match string) string {
		key := strings.TrimSuffix(strings.TrimPrefix(match, "${"), "}")
		if value, ok := values[key]; ok {
			return value
		}
		return match
	})
}

func sha256Stream(r io.Reader) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
