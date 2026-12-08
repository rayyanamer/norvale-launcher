#!/usr/bin/env bash
set -euo pipefail

wails3 package GOOS=linux

# Individual formats, when only one distribution package is needed:
# wails3 task linux:create:appimage
# wails3 task linux:create:deb
# wails3 task linux:create:rpm
# wails3 task linux:create:aur
