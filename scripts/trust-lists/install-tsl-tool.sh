#!/usr/bin/env bash
# Install a pinned g119612 tsl-tool release and prove it is the one we expect.
#
#   install-tsl-tool.sh <version> <sha256-amd64> [dest-dir]
#
# The pinned digest is the only check: g119612 releases carry no build
# attestation. They hold an amd64 binary only, built for baseline x86-64
# from v0.8.4.
set -euo pipefail

VERSION="$1"; WANT="$2"; DEST="${3:-$HOME/.local/bin}"
REPO="sirosfoundation/g119612"

[[ "$(uname -m)" == x86_64 ]] || { echo "tsl-tool is released for x86_64 only, not $(uname -m)" >&2; exit 1; }
ASSET="tsl-tool-linux-amd64"

tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
curl -fsSL --proto '=https' --proto-redir '=https' --retry 5 --retry-all-errors --retry-delay 3 -o "$tmp/$ASSET" \
  "https://github.com/${REPO}/releases/download/${VERSION}/${ASSET}"

GOT="$(sha256sum "$tmp/$ASSET" | cut -d' ' -f1)"
if [[ "$GOT" != "$WANT" ]]; then
  echo "digest mismatch for ${ASSET} ${VERSION}: got ${GOT}, pinned ${WANT}" >&2
  exit 1
fi

mkdir -p "$DEST"
install -m 0755 "$tmp/$ASSET" "$DEST/tsl-tool"
echo "$DEST" >> "${GITHUB_PATH:-/dev/null}"
"$DEST/tsl-tool" -version
