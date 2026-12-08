#!/usr/bin/env bash
set -euo pipefail

wails3 package GOOS=darwin
wails3 task darwin:package:dmg

# Universal Apple Silicon + Intel binary:
# wails3 task darwin:package:universal
#
# Optional PKG after staging an .app bundle for installation into /Applications:
# pkgbuild --root staged-root --identifier com.norvale.launcher \
#   --version 0.1.0 --install-location /Applications bin/Norvale-Launcher.pkg
#
# Optional signing + notarization:
# wails3 task darwin:sign
# wails3 task darwin:sign:notarize
