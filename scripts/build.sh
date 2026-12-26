#!/usr/bin/env bash
# Compila los JAR y el binario.
#   scripts/build.sh            binario para este equipo en dist/jrun
#   scripts/build.sh 1.2.3      paquetes para Linux y macOS en dist/
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION="${1:-}"
VERSION="${VERSION#v}"
MODULE="github.com/JohanLeonardoIbarra/jrun"

(cd java && "${GRADLE:-gradle}" -q assets)
mkdir -p dist

build() { # os arch versión destino
  CGO_ENABLED=0 GOOS="$1" GOARCH="$2" go build -trimpath \
    -ldflags="-s -w -X ${MODULE}/cmd.Version=$3" -o "$4" .
}

if [[ -z "$VERSION" ]]; then
  build "$(go env GOOS)" "$(go env GOARCH)" dev dist/jrun
  echo "dist/jrun"
  exit
fi

rm -f dist/*.tar.gz dist/checksums.txt
for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
  os="${target%/*}" arch="${target#*/}"
  stage="$(mktemp -d)"
  build "$os" "$arch" "$VERSION" "$stage/jrun"
  tar -C "$stage" -czf "dist/jrun_${VERSION}_${os}_${arch}.tar.gz" jrun
  rm -rf "$stage"
done
cd dist
if command -v sha256sum >/dev/null; then sha256sum ./*.tar.gz; else shasum -a 256 ./*.tar.gz; fi > checksums.txt
cat checksums.txt
