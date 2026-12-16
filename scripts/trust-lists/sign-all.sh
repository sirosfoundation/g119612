#!/usr/bin/env bash
set -euo pipefail

LISTS="${1:?usage: sign-all.sh <lists> <signer> <stage>}"
SIGNER="${2:?signer missing}"
SIGNER="$(CDPATH='' cd -- "$(dirname -- "$SIGNER")" && pwd -P)/$(basename -- "$SIGNER")"
STAGE="${3:?stage missing}"
HERE="$(cd "$(dirname "$0")" && pwd)"

error() {
  if [ "${GITHUB_ACTIONS:-}" = true ]; then echo "::error::$*" >&2
  else echo "error: $*" >&2; fi
}

LISTS="$(cd "$LISTS" 2>/dev/null && pwd -P)" || { error "lists directory does not exist"; exit 1; }
STAGE_PATH="$(realpath -m -- "$STAGE")" || { error "cannot resolve stage path"; exit 1; }
SIGNER_PATH="$(realpath -e -- "$SIGNER")" || { error "signer certificate does not exist"; exit 1; }
paths_overlap() {
  local first=$1 second=$2
  [[ "$first" == "$second" || "$second" == "/" || "$first" == "$second/"* ||
    "$first" == "/" || "$second" == "$first/"* ]]
}
if paths_overlap "$STAGE_PATH" "$LISTS" || paths_overlap "$STAGE_PATH" "$SIGNER" ||
    paths_overlap "$STAGE_PATH" "$SIGNER_PATH"; then
  error "stage path overlaps the lists directory or signer certificate"
  exit 1
fi

[ -n "${PKCS11_PIN:-}" ] || { error "PKCS11_PIN is not set in environment ${ENVIRONMENT:-}"; exit 1; }
case "$PKCS11_PIN" in *[\;\#\?%]*|*[[:cntrl:]]*)
  error "PKCS11_PIN holds a character a PKCS#11 URI cannot carry here (; # ? % or a control character)"; exit 1 ;;
esac
if [ -n "${PKCS11_CONFIG:-}" ]; then
  case "${PKCS11_CONFIG_ENV:-}" in YUBIHSM_PKCS11_CONF|SOFTHSM2_CONF) ;;
    *) error "pkcs11-config-env must be YUBIHSM_PKCS11_CONF or SOFTHSM2_CONF"; exit 1 ;;
  esac
  export "$PKCS11_CONFIG_ENV=$PKCS11_CONFIG"
fi
"$HERE/hsm-audit-drain.sh" check
"$HERE/check-signer.sh" "$SIGNER" "$KEY_ID" "$PKCS11_MODULE" "$TOKEN_LABEL" "$KEY_LABEL"
export PKCS11_URI="pkcs11:module=$PKCS11_MODULE;pin=$PKCS11_PIN;token=$TOKEN_LABEL"
export PKCS11_KEY_LABEL="$KEY_LABEL" PKCS11_CERT="file:$SIGNER" PKCS11_KEY_ID="$KEY_ID"
rm -rf "$STAGE"; mkdir -p "$STAGE"
STAGE="$(cd "$STAGE" && pwd)"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
n=0
for dir in "$LISTS"/*/; do
  [ -f "$dir/scheme.yaml" ] || [ -f "$dir/lotl.yaml" ] || continue
  name="$(basename "$dir")"
  if [ "${GITHUB_ACTIONS:-}" = true ]; then echo "::group::$name"; else echo "$name"; fi
  "$HERE/hsm-audit-drain.sh" "list-$name"
  out="$WORK/$name"; mkdir -p "$out"
  "$HERE/sign-list.sh" "$(cd "$dir" && pwd)" "$out" "${PUBLISHED_URL:-}"
  for f in "$out"/*; do
    [ -e "$f" ] || { error "$name published nothing"; exit 1; }
    base="$(basename "$f")"
    [ ! -e "$STAGE/$base" ] || { error "$name and an earlier list both publish $base"; exit 1; }
    mv "$f" "$STAGE/$base"
  done
  n=$((n + 1))
  if [ "${GITHUB_ACTIONS:-}" = true ]; then echo "::endgroup::"; fi
done
[ "$n" -gt 0 ] || { error "no lists in $LISTS"; exit 1; }
[ ! -e "$STAGE/signer.pem" ] || { error "a list publishes signer.pem"; exit 1; }
cp "$SIGNER" "$STAGE/signer.pem"
"$HERE/hsm-audit-drain.sh" end
echo "Signed $n lists."
