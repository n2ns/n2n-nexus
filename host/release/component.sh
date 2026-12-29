#!/usr/bin/env bash
# Build the Host for the desktop distribution. The caller signs macOS binaries.
set -euo pipefail
if ! [[ $# = 3 && $1 =~ ^(windows-x64|macos-arm64|linux-x64|linux-arm64)$ && $2 =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    echo "usage: $0 <windows-x64|macos-arm64|linux-x64|linux-arm64> <version> <output-directory>" >&2
    exit 2
fi
mkdir -p -- "$3"
out=$(cd -- "$3" && pwd)
cd "$(dirname "$0")/../.."
flags="-s -w -X main.version=$2 -X nexus/host/internal/config.BundleVersion=$2"
if [[ -n ${NEXUS_UPDATE_URL:-} ]]; then
    [[ $NEXUS_UPDATE_URL != *[[:space:]]* ]] || exit 2
    flags+=" -X nexus/host/internal/update.releaseURL=$NEXUS_UPDATE_URL"
fi
export CGO_ENABLED=0
suffix=''
case $1 in
    windows-x64) export GOOS=windows GOARCH=amd64; suffix=.exe ;;
    macos-arm64)
        [[ $(uname -sm) == "Darwin arm64" ]] || { echo "Build on an Apple silicon Mac." >&2; exit 1; }
        export MACOSX_DEPLOYMENT_TARGET=13.3
        export GOOS=darwin GOARCH=arm64 CGO_ENABLED=1 CGO_CFLAGS="-O2 -mmacosx-version-min=$MACOSX_DEPLOYMENT_TARGET" ;;
    linux-x64) export GOOS=linux GOARCH=amd64 ;;
    linux-arm64) export GOOS=linux GOARCH=arm64 ;;
esac
go build -trimpath -ldflags "$flags" -o "$out/n2n-nexus-host$suffix" ./host/cmd/n2n-nexus-host
if [[ $GOOS == windows ]]; then
    go build -trimpath -ldflags "$flags -H=windowsgui" -o "$out/n2n-nexus-host-tray.exe" ./host/cmd/n2n-nexus-host
fi
if [[ ${NEXUS_DESKTOP_UPDATER:-} == 1 ]]; then
    go build -trimpath -ldflags "$flags" -o "$out/mr-six-update$suffix" ./host/cmd/mr-six-update
fi
