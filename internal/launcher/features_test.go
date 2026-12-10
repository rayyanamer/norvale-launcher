package launcher

import (
	"archive/zip"
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
)

func TestCustomGamePathCreateUpdateResetAndPersistence(t *testing.T) {
	dataDir := t.TempDir()
	service, err := NewService(dataDir)
	if err != nil {
		t.Fatal(err)
	}

	custom := filepath.Join(t.TempDir(), "my custom minecraft")
	instance, err := service.CreateInstance(CreateInstanceRequest{
		Name: "Custom", Version: "1.20.4", RAM: 4096, AccountType: AccountOffline, GamePath: custom,
	})
	if err != nil {
		t.Fatal(err)
	}
	if instance.GamePath != filepath.Clean(custom) {
		t.Fatalf("GamePath=%q want %q", instance.GamePath, custom)
	}

	gameDir, err := service.instanceGameDir(instance.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gameDir != filepath.Clean(custom) {
		t.Fatalf("gameDir=%q want %q", gameDir, custom)
	}
	for _, folder := range instanceDirectoryFolders {
		if info, err := os.Stat(filepath.Join(custom, folder)); err != nil || !info.IsDir() {
			t.Fatalf("folder %s: %v", folder, err)
		}
	}

	reopened, err := NewService(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	listed := reopened.ListInstances()
	if len(listed) != 1 || listed[0].GamePath != filepath.Clean(custom) {
		t.Fatalf("not persisted: %+v", listed)
	}

	replacement := filepath.Join(t.TempDir(), "replacement")
	updated, err := reopened.SetInstanceGamePath(instance.ID, replacement)
	if err != nil {
		t.Fatal(err)
	}
	if updated.GamePath != filepath.Clean(replacement) {
		t.Fatalf("updated=%q", updated.GamePath)
	}
	gameDir, err = reopened.instanceGameDir(instance.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gameDir != filepath.Clean(replacement) {
		t.Fatalf("replacement gameDir=%q", gameDir)
	}

	reset, err := reopened.SetInstanceGamePath(instance.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if reset.GamePath != "" {
		t.Fatalf("reset=%q", reset.GamePath)
	}
	gameDir, err = reopened.instanceGameDir(instance.ID)
	if err != nil {
		t.Fatal(err)
	}
	isolated, err := reopened.instanceRoot(instance.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gameDir != filepath.Join(isolated, "minecraft") {
		t.Fatalf("isolated gameDir=%q", gameDir)
	}
}

func TestCustomGamePathRejectsFileAndRoot(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := validateGamePath(file); err == nil {
		t.Fatal("file accepted as directory")
	}
	if _, err := validateGamePath(string(os.PathSeparator)); err == nil {
		t.Fatal("filesystem root accepted")
	}
}

func TestWallpaperCatalogAndPersistence(t *testing.T) {
	wallpapers := ListWallpapers()
	if len(wallpapers) < 4 {
		t.Fatalf("wallpapers=%+v", wallpapers)
	}
	for _, wallpaper := range wallpapers {
		if wallpaper.ID == "" || wallpaper.Name == "" || wallpaper.Path == "" {
			t.Fatalf("incomplete wallpaper %+v", wallpaper)
		}
	}

	dataDir := t.TempDir()
	service, err := NewService(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if got := service.GetWallpaper(); got != DefaultWallpaper {
		t.Fatalf("default=%q", got)
	}
	chosen := wallpapers[1].ID
	if err := service.SetWallpaper(chosen); err != nil {
		t.Fatal(err)
	}
	if got := service.GetWallpaper(); got != chosen {
		t.Fatalf("chosen=%q", got)
	}
	if err := service.SetWallpaper("not-a-wallpaper"); err == nil {
		t.Fatal("invalid wallpaper accepted")
	}

	reopened, err := NewService(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.GetWallpaper(); got != chosen {
		t.Fatalf("persisted=%q want %q", got, chosen)
	}
}

func TestMergeLoaderProfile(t *testing.T) {
	base := &VersionJSON{ID: "1.20.4", MainClass: "net.minecraft.client.main.Main", Libraries: []Library{{Name: "base:base:1"}}, Arguments: &VersionArguments{Game: []Argument{{Value: []string{"--base"}}}, JVM: []Argument{{Value: []string{"-Dbase"}}}}, Downloads: VersionDownloads{Client: &Artifact{URL: "client"}}, AssetIndex: AssetIndex{ID: "1.20"}}
	loader := &VersionJSON{ID: "fabric-loader-test-1.20.4", MainClass: "net.fabricmc.loader.impl.launch.knot.KnotClient", Libraries: []Library{{Name: "net.fabricmc:fabric-loader:test", URL: "https://maven.fabricmc.net/"}}, Arguments: &VersionArguments{Game: []Argument{{Value: []string{"--loader"}}}, JVM: []Argument{{Value: []string{"-Dloader"}}}}}
	merged := mergeLoaderProfile(base, loader)
	if merged.MainClass != loader.MainClass || len(merged.Libraries) != 2 || merged.Downloads.Client == nil || merged.Downloads.Client.URL != "client" || merged.AssetIndex.ID != "1.20" {
		t.Fatalf("merged=%+v", merged)
	}
	if len(merged.Arguments.Game) != 2 || len(merged.Arguments.JVM) != 2 {
		t.Fatalf("arguments=%+v", merged.Arguments)
	}
	if len(base.Libraries) != 1 || base.MainClass != "net.minecraft.client.main.Main" {
		t.Fatal("base profile mutated")
	}
}

func TestInstanceModLoaderPersistence(t *testing.T) {
	dataDir := t.TempDir()
	service, err := NewService(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	instance, err := service.CreateInstance(CreateInstanceRequest{Name: "Fabric World", Version: "1.20.4", RAM: 3072, AccountType: AccountOffline, ModLoader: ModLoaderFabric, ModLoaderVersion: "0.16.9"})
	if err != nil {
		t.Fatal(err)
	}
	if instance.ModLoader != ModLoaderFabric || instance.ModLoaderVersion != "0.16.9" {
		t.Fatalf("instance=%+v", instance)
	}
	updated, err := service.SetInstanceModLoader(instance.ID, ModLoaderQuilt, "0.27.0")
	if err != nil {
		t.Fatal(err)
	}
	if updated.ModLoader != ModLoaderQuilt || updated.ModLoaderVersion != "0.27.0" {
		t.Fatalf("updated=%+v", updated)
	}
	if _, err := service.SetInstanceModLoader(instance.ID, ModLoaderVanilla, "ignored"); err != nil {
		t.Fatal(err)
	} // reset
	vanilla, err := service.SetInstanceModLoader(instance.ID, ModLoaderVanilla, "")
	if err != nil {
		t.Fatal(err)
	}
	if vanilla.ModLoaderVersion != "" {
		t.Fatalf("vanilla version=%q", vanilla.ModLoaderVersion)
	}
	reopened, err := NewService(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	listed := reopened.ListInstances()
	if len(listed) != 1 || listed[0].ModLoader != ModLoaderVanilla {
		t.Fatalf("persisted=%+v", listed)
	}
	if _, err := service.SetInstanceModLoader(instance.ID, "unknown", ""); err == nil {
		t.Fatal("unknown loader accepted")
	}
}

func TestSavedWorldScanning(t *testing.T) {
	service, err := NewService(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	instance, err := service.CreateInstance(CreateInstanceRequest{Name: "Worlds", Version: "1.20.4", RAM: 2048, AccountType: AccountOffline})
	if err != nil {
		t.Fatal(err)
	}
	gameDir, err := service.instanceGameDir(instance.ID)
	if err != nil {
		t.Fatal(err)
	}
	worldDir := filepath.Join(gameDir, "saves", "My World")
	if err := os.MkdirAll(worldDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worldDir, "level.dat"), []byte("test"), 0o644); err != nil {
		t.Fatal(err)
	}

	worlds := service.ListSavedWorlds()
	if len(worlds) != 1 {
		t.Fatalf("worlds=%+v", worlds)
	}
	if worlds[0].Name != "My World" || worlds[0].InstanceID != instance.ID || worlds[0].InstanceName != instance.Name {
		t.Fatalf("world=%+v", worlds[0])
	}
}

func TestElyBySessionAndAuthlibInjectorArgument(t *testing.T) {
	account := Account{Type: AccountElyBy, Username: "Player", UUID: "b50ad385829d3141a2167e7d7539ba7f", AccessToken: "cached-token", ClientToken: "client-token", ServerURL: ElyByServerURL}
	session := SessionFromAccount(account)
	if !session.ElyBy || session.Username != "Player" || session.AccessToken != "cached-token" || session.UUID != NormalizeUUID(account.UUID) {
		t.Fatalf("session=%+v", session)
	}
	if session.UserType != "mojang" {
		t.Fatalf("user type=%q", session.UserType)
	}

	cacheRoot := t.TempDir()
	jarPath := filepath.Join(cacheRoot, "tools", "authlib-injector.jar")
	if err := os.MkdirAll(filepath.Dir(jarPath), 0o755); err != nil {
		t.Fatal(err)
	}
	jar, err := os.Create(jarPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(jar)
	writer, err := zw.Create("META-INF/MANIFEST.MF")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = writer.Write([]byte("Manifest-Version: 1.0\n"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := jar.Close(); err != nil {
		t.Fatal(err)
	}

	m := &Minecraft{CacheRoot: cacheRoot, HTTP: defaultHTTPClient()}
	version := &VersionJSON{MainClass: "net.minecraft.client.main.Main"}
	values := map[string]string{"version_name": "1.20.4", "version_type": "release"}
	args, err := buildLaunchArguments(context.Background(), version, values, session, []string{"-cp", "client.jar"}, "test", nil, m)
	if err != nil {
		t.Fatal(err)
	}
	wantAgent := "-javaagent:" + jarPath + "=" + ElyByServerURL
	found := false
	for _, arg := range args {
		if arg == wantAgent {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("missing %q in %#v", wantAgent, args)
	}
	if ElyByServerURL != "https://ely.by/api/authlib-injector" {
		t.Fatalf("ElyByServerURL=%q", ElyByServerURL)
	}
}

func TestExtractSkinURL(t *testing.T) {
	textures := []byte(`{"textures":{"SKIN":{"url":"https://skinsystem.ely.by/skins/Player.png"}}}`)
	value := base64.StdEncoding.EncodeToString(textures)
	profile := []byte(`{"id":"x","name":"Player","properties":[{"name":"textures","value":"` + value + `"}]}`)
	if got, want := extractSkinURL(profile), "https://skinsystem.ely.by/skins/Player.png"; got != want {
		t.Fatalf("skin=%q want %q", got, want)
	}
}
