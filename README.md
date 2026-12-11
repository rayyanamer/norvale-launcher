# Norvale Launcher

**Simple, cross-platform, offline-first Minecraft: Java Edition launcher** built with **Go**, **Wails v3**, a checked-in vanilla web frontend, and native packaging for **Windows, Linux, and macOS**.

## What it does

- **Offline-first:** cached version metadata, client jars, libraries, natives, assets, logging configuration, authlib-injector, portable Java runtimes, and per-instance files launch without network access. Network failures fall back to a complete cache; they do not invalidate cached launches.
- **Profiles**
  - **Offline:** any username; deterministic Java-compatible MD5 offline UUID generated from `"OfflinePlayer:" + username`; dummy `offline` access token.
  - **Ely.by:** Mojang-compatible Ely.by login; cached access/client tokens; Ely.by skins and profile textures; per-instance profile selection; `-javaagent:<authlib-injector.jar>=https://ely.by/api/authlib-injector`. No password is persisted. Ely.by two-factor authentication accepts `password:token`. With no valid online session, cached Ely.by launches retain their cached token; launches without any cached Ely.by profile fall back to offline mode. Missing authlib-injector or unavailable online services do not prevent an otherwise cached launch.
- **Minecraft versions:** releases and snapshots from Mojang’s `version_manifest_v2.json`; cached manifests are used when offline.
- **Downloads:** client `client.jar`, libraries, OS-appropriate natives, assets, log4j configuration, and `authlib-injector`; parallel workers; atomic temporary files; **SHA-1 verification** for Minecraft artifacts and cache hits; existing verified cache is not downloaded again. Portable-runtime packages are checksum-verified when the runtime provider supplies checksums.
- **Java runtime:** detects `NORVALE_JAVA`, `JAVA_HOME`, `PATH`, and a compatible Java version; otherwise downloads a portable **Eclipse Temurin JRE/JDK** for the version’s required Java major version. Runtimes are cached. Supported runtime targets: Windows, Linux, and macOS; AMD64/ARM64 (plus best-effort x86 where providers support it).
- **Instances:** create/select instances; name, version, RAM, Offline or Ely.by, profile, **mod loader**, loader version, and optional **custom game directory**. By default each instance uses isolated `<app-data>/instances/<id>/minecraft`; a custom absolute path (including `~`) can point anywhere writable, or be reset to isolated. Custom + isolated directories include `saves`, `mods`, `resourcepacks`, `shaderpacks`, `screenshots`, `config`, `logs`, and natives. Shared immutable Minecraft files are cached separately.
- **Mod loaders:** **Vanilla**, **Fabric**, and **Quilt**. Fabric/Quilt loader versions auto-resolve when blank; official loader profiles are fetched/cached; loader libraries + JVM/game arguments + main class are merged with vanilla; vanilla client/assets/natives are shared; `mods` can be added in each instance’s `mods` folder.
- **Launch arguments:** Mojang legacy `minecraftArguments`, modern conditional `arguments.jvm` / `arguments.game`, OS/feature rules, placeholders, native/library/classpath paths, assets, version type, instance `-Xmx<RAM>M`, UTF-8, natives, logging, Ely.by authlib-injector, and Fabric/Quilt loader profiles.
- **Logs:** live stdout/stderr streaming to the UI and a bounded in-memory console. Known session secrets are redacted; passwords/tokens are neither printed nor committed. Process cancellation stops the game.
- **Multiple wallpapers:** five checked-in original Mojang wallpapers, including Minecraft Java Edition; persisted selection; automatic light/dark contrast.
- **Composed reworked UI:** **flexible dynamically-resizable** app, initially **1280×720 (16:9)**, minimum **800×600**; responsive scaling; generated **Minecraft pixel typeface** (regular + bold); subtle animations (with reduced-motion + setting); top-left Account + top-right Settings; spacious centered Minecraft Java logo; bottom-center **Play**; small subtle **Instances** + **Folder** buttons; instance maker/manager; custom-path picker + reset; **only downloaded versions in Play picker**; full available versions in instance maker; version switching; RAM; profile + loader; **Quick Play**; Open game folder; instance details; progress; live console + clear + line count; **Settings:** defaults, Java runtime, downloads, loader, version filters, console, wallpaper, app preferences + reset; Installations / Realms / Skins / Patch Notes; saved-world scanning; **Ely.by + Offline skin-head-only** profiles; **native OS window controls**; official Minecraft logo/Java Edition art + MC icons + button textures; automatic `prefers-color-scheme` light/dark; no custom minimize/maximize/close buttons.
- **Instance Manager enhancements:** stats; search; filters (all/vanilla/Fabric/Quilt/Offline/Ely.by/custom); richer cards; version/RAM/profile/loader/location; custom + isolated paths; loader version; account; create/select; per-instance editing; Fabric + Quilt; quick launch.
- **Realms view:** lists real saved worlds across instances and launches their instance; it does not claim Mojang Realms connectivity. Offline profiles and Ely.by are supported; Mojang-only Realms require separate Mojang authentication.

## Requirements

Common:

- Go **1.26+**
- Wails v3 CLI **v3.1.0+**: `go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0`
- CGO build tools
- Node.js **24+** (optional frontend tooling; the checked-in `frontend/dist` needs no bundler)
- Network for first-time downloads; a complete cache works offline

### Windows

- WebView2 Runtime (normally present on Windows 10/11; generated NSIS installer includes a bootstrapper)
- For NSIS packages: `winget install NSIS.NSIS`
- For MSIX packages: Windows SDK / `makeappx` or `wails3 task install:msix:tools`

### Linux

Default Wails v3.1 GTK4/WebKitGTK 6.0 build. On Debian/Ubuntu-compatible systems, install:

```bash
sudo apt-get update
sudo apt-get install -y \
  build-essential pkg-config \
  libgtk-4-dev libwebkitgtk-6.0-dev \
  libayatana-appindicator3-dev librsvg2-dev \
  dpkg-dev rpm fakeroot
```

For Wails’ legacy GTK3 / WebKit2GTK 4.1 mode on supported distributions, install `libgtk-3-dev libwebkit2gtk-4.1-dev` and add `-tags gtk3`; that tag is scheduled for removal upstream. Run `wails3 doctor`. Native packages declare/bundle according to the Wails-generated package configuration; runtime webview packages must match the build variant on minimal systems. AppImage packaging uses Wails’ packager.

### macOS

- Xcode Command Line Tools (`xcode-select --install`)
- `hdiutil`, `pkgbuild`, `productsign` (system tools; `pkgbuild` is used by the optional PKG release step)
- Optional Apple Developer ID signing + notarization credentials

## Build

```bash
git clone https://github.com/rayyanamer/norvale-launcher.git
cd norvale-launcher
go mod download
wails3 build
```

Run development mode:

```bash
wails3 dev
```

Run tests:

```bash
go test ./... -count=1
```

The frontend source and built static assets are checked in at `frontend/dist`. Wails runs the checked-in no-op `build`/`build:dev` scripts; no React/Vite installation or cloud service is required.

## Installers and distributable packages

Outputs are placed in `bin/`. Packaging is native per OS; build each target on that OS (or use the included **GitHub Actions** matrix / Wails Docker cross-build support).

### Windows

```powershell
# NSIS installer
wails3 package GOOS=windows
# or
pwsh ./scripts/package-windows.ps1

# MSIX (Windows packaging tools required)
wails3 package GOOS=windows FORMAT=msix
pwsh ./scripts/package-windows.ps1 -Msix
```

Outputs include `bin/*-amd64-installer.exe` (or `*-arm64-installer.exe`) and optional `*.msix`. NSIS installs per user, creates Start Menu/uninstaller entries, and includes WebView2 setup. ARM64: `wails3 package GOOS=windows GOARCH=arm64`.

### Linux

```bash
wails3 package GOOS=linux
# or
./scripts/package-linux.sh
```

Builds AppImage, DEB, RPM, and Arch packages when their packaging tools/dependencies are available. Individual formats:

```bash
wails3 task linux:create:appimage
wails3 task linux:create:deb
wails3 task linux:create:rpm
wails3 task linux:create:aur
```

Common outputs: `bin/*.AppImage`, `bin/*.deb`, `bin/*.rpm`, `bin/archlinux/*`, `bin/*.pkg.tar.zst`. `GOARCH=arm64` can target ARM64 on suitable native/cross-build setups.

### macOS

```bash
wails3 package GOOS=darwin
wails3 task darwin:package:dmg
# or
./scripts/package-macos.sh
```

Outputs `bin/*.app` + `bin/*.dmg`. Universal Apple Silicon + Intel:

```bash
wails3 task darwin:package:universal
```

Optional `.pkg`, signing, and notarization (developer credentials required):

```bash
wails3 task darwin:sign
wails3 task darwin:sign:notarize
# The release workflow contains a `pkgbuild` PKG example.
```

## Release workflow

`.github/workflows/release.yml` runs **native Windows, Linux, and macOS runners** and uploads installers/packages. `.github/workflows/ci.yml` runs tests on all three OSes.

```bash
git tag v0.1.0
git push origin v0.1.0
```

A `v*` tag triggers packaging and attaches artifacts to a GitHub Release. `workflow_dispatch` builds artifacts without publishing a tagged release. Code signing/notarization is not faked; provide the Wails/Apple/Microsoft/RPM signing configuration in repository secrets/variables if required.

## Data, cache, and configuration

`NORVALE_LAUNCHER_DATA_DIR` overrides app data. Defaults:

- Windows: `%AppData%\NorvaleLauncher`
- Linux: `${XDG_CONFIG_HOME:-~/.config}/NorvaleLauncher` (or `~/.config`)
- macOS: `~/Library/Application Support/NorvaleLauncher`

Caches are under `<app-data>/cache`; instance data is under `<app-data>/instances`. Local `state.json` is written atomically with user-only permissions where supported. It may contain a cached Ely.by access/client token; it is not part of source control. Do not commit tokens. `NORVALE_JAVA` can point to a compatible `java` executable; `JAVA_HOME` is also honored.

## Project structure

```text
main.go                         Wails v3 application + embedded assets
internal/launcher/
  service.go                    Wails-bound accounts, instances, progress, logs, process lifecycle
  minecraft.go                  Manifest, version, downloads, assets, args, launch, authlib-injector
  minecraft_prepare.go          Cache warming + complete launch-command construction
  libraries.go                  Maven, conditional OS rules, natives
  download.go                   Parallel atomic downloads + SHA-1
  java.go                       Java discovery + portable runtime provisioning
  elyby.go                      Ely.by authentication + skins
  archive.go                    Safe ZIP / tar.gz extraction
  *_test.go                     Unit tests
frontend/dist/                  HTML + CSS + JS + generated Wails calls
build/                          Wails v3 generated Windows/Linux/macOS packaging
build/config.yml                Product metadata
.github/workflows/              CI + cross-platform release
scripts/                        Native package commands
```

## Notes on completeness

- Minecraft itself may require Java features, GPU/OpenGL libraries, sound, display, or network services installed by the host OS. The launcher provisions its own JVM, not a complete graphics stack.
- Offline launching requires a previously completed cache for the selected version and Java runtime. Creating a new instance or selecting an uncached version requires initial downloads.
- Ely.by in-game skins/session require Ely.by reachable at launch time and a valid cached token; launching the game itself remains possible offline.
- Unsigned packages may trigger OS trust prompts. Signing/notarization requires certificates supplied by the distributor.

## License

MIT. Minecraft is a trademark of Mojang Studios; this project is independent. Java runtime packages are downloaded from Eclipse Adoptium under their own licenses. Ely.by and authlib-injector are third-party services/software under their own licenses.
