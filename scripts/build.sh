#!/usr/bin/env bash
set -euo pipefail

VERSION="${1:-${VERSION:-0.0.1}}"
VERSION="${VERSION#v}"
OUT_DIR="${OUT_DIR:-dist}"
MODULE="github.com/johan/gradle-tools"

TARGETS=(
  "linux/amd64"
  "linux/arm64"
  "darwin/amd64"
  "darwin/arm64"
)

rm -rf "${OUT_DIR}"
mkdir -p "${OUT_DIR}"

echo "Building jrun v${VERSION} for Linux/WSL and macOS..."

for target in "${TARGETS[@]}"; do
  GOOS="${target%/*}"
  GOARCH="${target#*/}"
  ARCHIVE="jrun_${VERSION}_${GOOS}_${GOARCH}.tar.gz"
  STAGE_DIR="${OUT_DIR}/stage_${GOOS}_${GOARCH}"

  mkdir -p "${STAGE_DIR}"
  echo "  -> ${GOOS}/${GOARCH}"

  CGO_ENABLED=0 GOOS="${GOOS}" GOARCH="${GOARCH}" \
    go build -trimpath \
    -ldflags="-s -w -X ${MODULE}/cmd.Version=${VERSION}" \
    -o "${STAGE_DIR}/jrun" .

  chmod +x "${STAGE_DIR}/jrun"
  tar -C "${STAGE_DIR}" -czf "${OUT_DIR}/${ARCHIVE}" jrun
  rm -rf "${STAGE_DIR}"
done

(
  cd "${OUT_DIR}"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum *.tar.gz > checksums.txt
  else
    shasum -a 256 *.tar.gz > checksums.txt
  fi
)

echo "Done. Artifacts in ${OUT_DIR}/:"
ls -lh "${OUT_DIR}"
