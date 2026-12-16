#!/usr/bin/env bash
set -euo pipefail

TAG="${1:?usage: publish-release.sh <tag> <dir>}"
DIR="${2:?release directory missing}"

if gh release view "$TAG" > /dev/null 2>&1; then
  gh release upload "$TAG" "$DIR"/* --clobber
else
  gh release create "$TAG" "$DIR"/* --title "tsl-tool $TAG" --generate-notes
fi
