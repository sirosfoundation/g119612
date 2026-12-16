#!/usr/bin/env bash
set -euo pipefail

LISTS="${1:?usage: check-inputs.sh <lists> <signer-cert> <work-dir>}"
SIGNER="${2:?signer certificate missing}"
WORK="${3:?work directory missing}"

error() {
  if [ "${GITHUB_ACTIONS:-}" = true ]; then echo "::error::$*" >&2
  else echo "error: $*" >&2; fi
}

[ -d "$LISTS" ] || { error "$LISTS does not exist"; exit 1; }
if [ -L "$LISTS" ] || [ -n "$(find "$LISTS" -type l -print -quit)" ]; then
  error "$LISTS holds symbolic links"; exit 1
fi
case "${PKCS11_CONFIG_ENV:-}" in YUBIHSM_PKCS11_CONF|SOFTHSM2_CONF) ;;
  *) error "pkcs11-config-env must be YUBIHSM_PKCS11_CONF or SOFTHSM2_CONF"; exit 1 ;;
esac
[[ ${KEY_ID:-} =~ ^[0-9a-fA-F]{1,4}$ ]] || { error "key-id must be hex"; exit 1; }
if [ ! -f "$SIGNER" ] || [ -L "$SIGNER" ]; then error "$SIGNER is missing"; exit 1; fi
SIGNER="$(cd "$(dirname "$SIGNER")" && pwd)/$(basename "$SIGNER")"
printf 'SIGNER=%s\n' "$SIGNER"

if [ -n "${ANCHOR_URLS:-}" ]; then
  dir="$WORK/anchors"; mkdir -p "$dir"
  jq -e 'type == "object" and length > 0 and all(.[]; type == "string" and startswith("https://"))' <<<"$ANCHOR_URLS" >/dev/null \
    || { error "anchors must map LoTE types to https:// URLs"; exit 1; }
  i=0; echo '{}' > "$dir/anchors.json"
  while IFS=$'\t' read -r type url; do
    i=$((i + 1))
    curl -fsS --proto '=https' --proto-redir '=https' --retry 3 -o "$dir/$i.pem" "$url"
    openssl x509 -in "$dir/$i.pem" -noout || { error "$url is not a PEM certificate"; exit 1; }
    jq --arg t "$type" --arg p "$dir/$i.pem" '.[$t] = $p' "$dir/anchors.json" > "$dir/a.tmp" && mv "$dir/a.tmp" "$dir/anchors.json"
  done < <(jq -r 'to_entries[] | [.key, .value] | @tsv' <<<"$ANCHOR_URLS")
  printf 'ANCHORS=%s\n' "$(cd "$dir" && pwd)/anchors.json"
fi
