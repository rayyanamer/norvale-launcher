package launcher

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestOfflineUUIDMatchesJavaNameUUIDFromBytes(t *testing.T) {
	// Verified independently with Java 27 UUID.nameUUIDFromBytes for
	// "OfflinePlayer:Notch"; Java uses MD5 + version 3 + RFC 4122 variant.
	const want = "b50ad385-829d-3141-a216-7e7d7539ba7f"
	if got := OfflineUUID("Notch"); got != want {
		t.Fatalf("OfflineUUID(Notch) = %s, want %s", got, want)
	}
	if OfflineUUID("Notch") != OfflineUUID("Notch") {
		t.Fatal("offline UUID is not deterministic")
	}
	if OfflineUUID("Notch") == OfflineUUID("notch") {
		t.Fatal("offline UUID must be case-sensitive for the exact username")
	}
}

func TestOfflineSessionUsesDummyTokenAndOfflineProfile(t *testing.T) {
	session := OfflineSession("Notch")
	if session.Username != "Notch" || session.UUID != OfflineUUID("Notch") || session.AccessToken != "offline" {
		t.Fatalf("unexpected offline session: %+v", session)
	}
	if session.ElyBy || session.UserType != "offline" {
		t.Fatalf("unexpected account type: %+v", session)
	}
}

func TestNormalizeUUID(t *testing.T) {
	const compact = "b50ad385829d3141a2167e7d7539ba7f"
	const hyphenated = "b50ad385-829d-3141-a216-7e7d7539ba7f"
	if got := NormalizeUUID(compact); got != hyphenated {
		t.Fatalf("NormalizeUUID(%q) = %q", compact, got)
	}
	if got := NormalizeUUID(strings.ToUpper(compact)); got != hyphenated {
		t.Fatalf("NormalizeUUID(upper) = %q", got)
	}
}

func TestMavenArtifactPath(t *testing.T) {
	tests := map[string]string{
		"org.lwjgl:lwjgl:3.3.1":               "org/lwjgl/lwjgl/3.3.1/lwjgl-3.3.1.jar",
		"com.mojang:authlib:3.11.49":          "com/mojang/authlib/3.11.49/authlib-3.11.49.jar",
		"org.lwjgl:lwjgl:3.3.1:natives-linux": "org/lwjgl/lwjgl/3.3.1/lwjgl-3.3.1-natives-linux.jar",
	}
	for coordinate, want := range tests {
		got, err := MavenArtifactPath(coordinate)
		if err != nil {
			t.Fatalf("MavenArtifactPath(%q): %v", coordinate, err)
		}
		if got != want {
			t.Fatalf("MavenArtifactPath(%q) = %q, want %q", coordinate, got, want)
		}
	}
	if _, err := MavenArtifactPath("not-a-maven-coordinate"); err == nil {
		t.Fatal("expected invalid coordinate error")
	}
}

func TestArgumentUnmarshalConditionalValues(t *testing.T) {
	input := []byte(`[
		"--demo",
		{"value":"-Xmx1G","rules":[{"action":"allow","os":{"name":"windows"}}]},
		{"value":["a","b"],"rules":[{"action":"disallow","os":{"name":"osx"}}]}
	]`)
	var args []Argument
	if err := json.Unmarshal(input, &args); err != nil {
		t.Fatal(err)
	}
	if len(args) != 3 || args[0].Value[0] != "--demo" || args[1].Value[0] != "-Xmx1G" || !reflect.DeepEqual(args[2].Value, []string{"a", "b"}) {
		t.Fatalf("unexpected args: %+v", args)
	}
	if len(args[1].Rules) != 1 || args[1].Rules[0].OS.Name != "windows" {
		t.Fatalf("rules not decoded: %+v", args[1].Rules)
	}
}

func TestRulesAllowOSAndDisallow(t *testing.T) {
	allowCurrent := []Rule{{Action: "allow", OS: &RuleOS{Name: currentMojangOS()}}}
	if !rulesAllow(allowCurrent) {
		t.Fatal("current OS allow rule did not match")
	}
	otherOS := "windows"
	if currentMojangOS() == "windows" {
		otherOS = "linux"
	}
	if rulesAllow([]Rule{{Action: "allow", OS: &RuleOS{Name: otherOS}}}) {
		t.Fatal("rule for another OS matched")
	}
	if !rulesAllow([]Rule{{Action: "allow", OS: &RuleOS{Name: otherOS}}, {Action: "allow", OS: &RuleOS{Name: currentMojangOS()}}}) {
		t.Fatal("last matching rule should win")
	}
	if rulesAllow([]Rule{{Action: "allow", Features: map[string]bool{"has_custom_resolution": true}}}) {
		t.Fatal("unprovided feature should not match")
	}
}

func TestBuildLaunchArgumentsLegacyAndSessionPlaceholders(t *testing.T) {
	version := &VersionJSON{
		ID:                 "1.12.2",
		Type:               "release",
		MainClass:          "net.minecraft.client.main.Main",
		MinecraftArguments: "--username ${auth_player_name} --version ${version_name} --gameDir ${game_directory} --assetsDir ${assets_root} --assetIndex ${assets_index_name} --uuid ${auth_uuid} --accessToken ${auth_access_token} --userType ${user_type}",
	}
	session := OfflineSession("Notch")
	values := map[string]string{
		"version_name":      version.ID,
		"game_directory":    filepath.Join("tmp", "instance"),
		"assets_root":       filepath.Join("tmp", "assets"),
		"assets_index_name": "1.12",
		"version_type":      "release",
	}
	args, err := buildLaunchArguments(context.Background(), version, values, session, []string{"-cp", "client.jar"}, "", nil, &Minecraft{})
	if err != nil {
		t.Fatal(err)
	}
	if args[0] != "-cp" || args[1] != "client.jar" || args[2] != version.MainClass {
		t.Fatalf("JVM/main class order wrong: %#v", args)
	}
	game := args[3:]
	for i := 0; i+1 < len(game); i += 2 {
		key, value := game[i], game[i+1]
		switch key {
		case "--username":
			if value != session.Username {
				t.Fatalf("username = %q", value)
			}
		case "--uuid":
			if value != session.UUID {
				t.Fatalf("UUID = %q", value)
			}
		case "--accessToken":
			if value != session.AccessToken {
				t.Fatalf("token = %q", value)
			}
		}
	}
	for _, arg := range args {
		if strings.Contains(arg, "${") {
			t.Fatalf("unsubstituted placeholder in %#v", args)
		}
	}
}

func TestBuildJVMArgsSubstitutesAndAddsClasspathAndNatives(t *testing.T) {
	values := map[string]string{"natives_directory": "natives", "classpath": "client.jar", "launcher_name": "NorvaleLauncher", "launcher_version": AppVersion}
	args, err := buildJVMArgs(nil, &VersionJSON{}, values, "client.jar", "natives", "")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"-Djava.library.path=natives",
		"-Dminecraft.launcher.brand=NorvaleLauncher",
		"-Dminecraft.launcher.version=" + AppVersion,
		"-cp", "client.jar",
	}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("args=%#v want=%#v", args, want)
	}
}

func TestRemoveMemoryArgsAndClampRAM(t *testing.T) {
	in := []string{"-Xmx1G", "-Xms1G", "-Dx=y"}
	if got := removeMemoryArgs(in); !reflect.DeepEqual(got, []string{"-Dx=y"}) {
		t.Fatalf("removeMemoryArgs=%#v", got)
	}
	if clampRAM(1) != 512 || clampRAM(4096) != 4096 || clampRAM(999999) != 32768 {
		t.Fatal("RAM clamp failed")
	}
}

func TestParseJavaMajorAndSatisfies(t *testing.T) {
	tests := map[string]int{
		`openjdk version "1.8.0_392"`:   8,
		`java version "1.8.0_392"`:      8,
		`openjdk version "17.0.9" 2023`: 17,
		`openjdk version "21.0.1" 2023`: 21,
		`openjdk version "17.0.1-ea"`:   17,
		`openjdk version "22-internal"`: 22,
	}
	for output, want := range tests {
		if got := ParseJavaMajor(output); got != want {
			t.Fatalf("ParseJavaMajor(%q)=%d want %d", output, got, want)
		}
	}
	if !JavaSatisfies(17, 17) || !JavaSatisfies(21, 17) || JavaSatisfies(11, 17) || JavaSatisfies(17, 8) {
		t.Fatal("JavaSatisfies failed")
	}
}

func TestSafeJoinRejectsTraversal(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"../x", `..\x`, "/etc/passwd", `C:\windows\system32`, "a/../../x"} {
		if _, err := safeJoin(root, name); err == nil {
			t.Fatalf("safeJoin accepted %q", name)
		}
	}
	if _, err := safeJoin(root, "a/b.txt"); err != nil {
		t.Fatalf("safeJoin rejected safe path: %v", err)
	}
}

func TestDownloadFileVerifiesSHA1AndUsesValidCache(t *testing.T) {
	payload := []byte("norvale launcher test payload")
	sum := sha1.Sum(payload)
	checksum := hex.EncodeToString(sum[:])
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		_, _ = w.Write(payload)
	}))
	defer server.Close()

	dest := filepath.Join(t.TempDir(), "nested", "file.bin")
	task := DownloadTask{URL: server.URL, Path: dest, SHA1: checksum, Label: "test"}
	if err := downloadFile(context.Background(), server.Client(), task); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dest)
	if err != nil || !reflect.DeepEqual(got, payload) {
		t.Fatalf("downloaded=%q err=%v", got, err)
	}

	// A verified cache returns before touching the network.
	if err := downloadFile(context.Background(), server.Client(), task); err != nil {
		t.Fatal(err)
	}
	if requests != 1 {
		t.Fatalf("requests=%d want 1", requests)
	}

	// A corrupt cache is replaced only after a verified replacement arrives.
	if err := os.WriteFile(dest, []byte("corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := downloadFile(context.Background(), server.Client(), task); err != nil {
		t.Fatal(err)
	}
	if !verifySHA1(dest, checksum) {
		t.Fatal("cache was not repaired")
	}
}

func TestRunDownloadsParallelWithSHA1(t *testing.T) {
	payload := []byte("parallel payload")
	sum := sha1.Sum(payload)
	checksum := hex.EncodeToString(sum[:])
	var mu sync.Mutex
	active, maxActive := 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		active++
		if active > maxActive {
			maxActive = active
		}
		mu.Unlock()
		time.Sleep(30 * time.Millisecond)
		_, _ = w.Write(payload)
		mu.Lock()
		active--
		mu.Unlock()
	}))
	defer server.Close()

	root := t.TempDir()
	tasks := make([]DownloadTask, 12)
	for i := range tasks {
		tasks[i] = DownloadTask{URL: server.URL, Path: filepath.Join(root, fmt.Sprint(i)), SHA1: checksum}
	}
	if err := RunDownloads(context.Background(), server.Client(), tasks, "download", "", nil); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	observed := maxActive
	mu.Unlock()
	if observed < 2 {
		t.Fatalf("downloads were not parallel; max active=%d", observed)
	}
	for _, task := range tasks {
		if !verifySHA1(task.Path, checksum) {
			t.Fatalf("checksum failed for %s", task.Path)
		}
	}
}

func TestRunDownloadsOneFailureDoesNotCancelOthers(t *testing.T) {
	payload := []byte("healthy independent download")
	sum := sha1.Sum(payload)
	checksum := hex.EncodeToString(sum[:])
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bad" {
			_, _ = w.Write([]byte("not the expected payload"))
			return
		}
		_, _ = w.Write(payload)
	}))
	defer server.Close()

	root := t.TempDir()
	badDest := filepath.Join(root, "bad")
	goodDest := filepath.Join(root, "good")
	err := RunDownloads(context.Background(), server.Client(), []DownloadTask{
		{URL: server.URL + "/bad", Path: badDest, SHA1: checksum, Label: "bad"},
		{URL: server.URL + "/good", Path: goodDest, SHA1: checksum, Label: "good"},
	}, "download", "", nil)
	if err == nil {
		t.Fatal("expected incomplete-work error")
	}
	if !verifySHA1(goodDest, checksum) {
		t.Fatal("healthy independent file was cancelled")
	}
	if verifySHA1(badDest, checksum) {
		t.Fatal("invalid file was installed")
	}
}

func TestDownloadFileRejectsSHA1Mismatch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("wrong")) }))
	defer server.Close()
	dest := filepath.Join(t.TempDir(), "bad")
	err := downloadFile(context.Background(), server.Client(), DownloadTask{URL: server.URL, Path: dest, SHA1: strings.Repeat("0", 40)})
	if err == nil || !strings.Contains(err.Error(), "SHA-1 mismatch") {
		t.Fatalf("err=%v", err)
	}
	if _, statErr := os.Stat(dest); !os.IsNotExist(statErr) {
		t.Fatalf("invalid destination was created: %v", statErr)
	}
}

func TestServiceInstanceIsolationAndSecretFreeAccounts(t *testing.T) {
	dataDir := t.TempDir()
	service, err := NewService(dataDir)
	if err != nil {
		t.Fatal(err)
	}

	account, err := service.AddOfflineAccount("Notch")
	if err != nil {
		t.Fatal(err)
	}
	if account.ID == "" || account.UUID != OfflineUUID("Notch") {
		t.Fatalf("account=%+v", account)
	}
	encoded, _ := json.Marshal(account)
	for _, forbidden := range []string{"accessToken", "clientToken", "password"} {
		if strings.Contains(string(encoded), `"`+forbidden+`"`) {
			t.Fatalf("secret field %q in view %s", forbidden, encoded)
		}
	}
	// The dummy token exists only in protected local state, never in AccountView.
	stateData, err := os.ReadFile(filepath.Join(dataDir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(stateData), `"accessToken": "offline"`) {
		t.Fatalf("state did not persist local token field")
	}

	created, err := service.CreateInstance(CreateInstanceRequest{Name: "My World", Version: "1.20.4", RAM: 4096, AccountType: AccountOffline, AccountID: account.ID})
	if err != nil {
		t.Fatal(err)
	}
	if created.RAM != 4096 || created.Version != "1.20.4" || created.Name != "My World" {
		t.Fatalf("instance=%+v", created)
	}
	if err := service.SelectInstance(created.ID); err != nil {
		t.Fatal(err)
	}

	gameDir, err := service.instanceGameDir(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(gameDir, filepath.Join(dataDir, "instances")) {
		t.Fatalf("not isolated: %s", gameDir)
	}
	if _, err := os.Stat(filepath.Join(gameDir, "mods")); err != nil {
		t.Fatal(err)
	}
	if _, err := service.instanceRoot("../../outside"); err == nil {
		t.Fatal("unsafe instance root accepted")
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dataDir, "state.json"))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("state permissions=%v err=%v", info.Mode(), err)
		}
	}

	// State survives restart; secrets are not exposed by ListAccounts.
	reopened, err := NewService(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(reopened.ListAccounts()) != 1 || len(reopened.ListInstances()) != 1 {
		t.Fatal("state was not persisted")
	}
}

func TestLoadVersionUsesCachedOffline(t *testing.T) {
	cacheRoot := t.TempDir()
	m := NewMinecraft(cacheRoot)
	versionID := "1.20.4"
	cachePath := m.versionCachePath(versionID)
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o755); err != nil {
		t.Fatal(err)
	}
	cached := VersionJSON{ID: versionID, Type: "release", MainClass: "net.minecraft.client.main.Main"}
	data, _ := json.Marshal(cached)
	if err := os.WriteFile(cachePath, data, 0o644); err != nil {
		t.Fatal(err)
	}

	// No network source is configured. A valid cache returns without contacting it.
	m.HTTP = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("network was contacted for a fully cached version")
		return nil, fmt.Errorf("offline")
	})}
	version, err := m.LoadVersion(context.Background(), versionID)
	if err != nil {
		t.Fatal(err)
	}
	if version.ID != versionID || version.MainClass != cached.MainClass {
		t.Fatalf("version=%+v", version)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) { return f(request) }

func TestSafeSlugAndValidation(t *testing.T) {
	if safeSlug("My World!") != "my-world" {
		t.Fatalf("slug=%q", safeSlug("My World!"))
	}
	if _, err := validateInstanceName(" \x00 "); err == nil {
		t.Fatal("invalid name accepted")
	}
	if _, err := validateUsername("has space"); err == nil {
		t.Fatal("invalid username accepted")
	}
}
