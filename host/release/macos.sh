#!/bin/bash
# Run from a clean export of the release commit on an Apple silicon Mac.
set -euo pipefail
version=${1:?usage: bash host/release/macos.sh X.Y.Z}
[[ $(uname -s) == Darwin && $(uname -m) == arm64 ]]
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]]
go vet ./...
go test ./host/...

mkdir -p dist
export COPYFILE_DISABLE=1
for arch in amd64 arm64; do
  stage="dist/darwin_$arch"
  mkdir -p "$stage"
  CGO_ENABLED=1 GOOS=darwin GOARCH="$arch" go build -trimpath \
    -ldflags "-s -w -X main.version=$version" -o "$stage/n2n-nexus-host" ./host/cmd/n2n-nexus-host
  cpu=$arch
  if [[ $cpu == amd64 ]]; then cpu=x86_64; fi
  lipo -verify_arch "$cpu" "$stage/n2n-nexus-host"
  if [[ $arch == arm64 ]]; then
    test "$("$stage/n2n-nexus-host" version)" = "$version"
  fi
  cp LICENSE "$stage/"
  tar -czf "dist/n2n-nexus-host_${version}_darwin_${arch}.tar.gz" -C "$stage" ./LICENSE ./n2n-nexus-host
done
cd dist
shasum -a 256 "n2n-nexus-host_${version}_darwin_"{amd64,arm64}.tar.gz > SHA256SUMS.darwin
