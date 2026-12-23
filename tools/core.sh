#!/usr/bin/env bash
# Builds the Go core for Android and the server programs that the app carries.
set -euo pipefail
cd "$(dirname "$0")/../core"
root=$(cd .. && pwd)
out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT
mobile=$(go list -m -f '{{.Version}}' golang.org/x/mobile)
GOBIN="$out" go install "golang.org/x/mobile/cmd/gomobile@$mobile" "golang.org/x/mobile/cmd/gobind@$mobile"
export PATH="$out:$PATH"
assets="$root/app/src/main/assets/server"
mkdir -p "$assets" "$root/tunnel/libs" "$root/tunnel/src/main/jniLibs"
for arch in amd64 arm64; do
  GOOS=linux GOARCH=$arch CGO_ENABLED=0 go build -trimpath -ldflags '-s -w' -o "$out/$arch" ./cmd/yoloserver
  gzip -9nc "$out/$arch" > "$assets/$arch"
done &
gomobile bind -target "${YOLO_TARGET:-android/arm64}" -androidapi 29 -javapkg org.pyfold.yolo.core -trimpath \
  -ldflags '-checklinkname=0 -s -w -extldflags=-Wl,-z,max-page-size=16384' -o "$out/core.aar" ./mobile
wait
unzip -qo "$out/core.aar" -d "$out/aar"
cp "$out/aar/classes.jar" "$root/tunnel/libs/core.jar"
cp -R "$out/aar/jni/." "$root/tunnel/src/main/jniLibs/"
