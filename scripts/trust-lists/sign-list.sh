#!/usr/bin/env bash
# sign-list.sh <list-dir> <out-dir> [<published-base-url>]
#
# Build and sign one trust list with tsl-tool into <out-dir>. The pipeline is
# fixed here and written as JSON with jq, so no directory name, URL or PIN is
# pasted into YAML, and a list directory cannot add steps or sources. The kind
# of list follows from its files:
#
#   lotl.yaml                     LoTL: generate-lotl, publish-lote
#   scheme.yaml with providers/   TSL: generate, publish (TSL XML), then
#                                 convert-to-lote, publish-lote (JSON, JWS; the
#                                 XML name is the TSL's)
#   scheme.yaml                   LoTE: generate-lote, publish-lote (JSON, JWS, XML)
#
# Signing uses PKCS11_URI, PKCS11_KEY_LABEL, PKCS11_CERT (the signer
# certificate, "file:<path>" or a token label) and PKCS11_KEY_ID.
#
# The sequence number continues from the published list: an unsigned dry run
# gives the output name, <published-base-url><name>.json is fetched, and the
# new list gets its LoTESequenceNumber plus one (or the list's own
# sequenceNumber if that is higher). A list that is not published yet (404)
# starts from its own sequenceNumber; any other failure to fetch refuses.
#
# With ANCHORS (a JSON file mapping LoTEType to a PEM certificate), a LoTE of
# a listed type must name that certificate and nothing else, and a type not in
# the file is refused. The check reads the generated list itself, so it holds
# whatever the input files look like.
set -euo pipefail

LIST="${1:?usage: sign-list.sh <list-dir> <out-dir> [<published-base-url>]}"
OUT="${2:?out-dir missing}"
BASE_URL="${3:-}"
: "${PKCS11_URI:?}" "${PKCS11_KEY_LABEL:?}" "${PKCS11_CERT:?}" "${PKCS11_KEY_ID:?}"

if [[ -n $BASE_URL && ! $BASE_URL =~ ^https://[^/]+(/.*)?/$ ]]; then
  echo "::error::published base URL must be https:// and end with /: $BASE_URL" >&2
  exit 1
fi

if [ -f "$LIST/lotl.yaml" ] && [ -f "$LIST/scheme.yaml" ]; then
  echo "::error::$LIST has both lotl.yaml and scheme.yaml" >&2; exit 1
elif [ -f "$LIST/lotl.yaml" ]; then
  KIND=lotl; META=lotl.yaml
elif [ -f "$LIST/scheme.yaml" ] && [ -d "$LIST/providers" ]; then
  KIND=tsl; META=scheme.yaml
elif [ -f "$LIST/scheme.yaml" ]; then
  KIND=lote; META=scheme.yaml
else
  echo "::error::$LIST has neither scheme.yaml nor lotl.yaml" >&2; exit 1
fi

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
cp -r "$LIST/." "$WORK/list"
mkdir "$WORK/dry"

pipeline() { # <out> [signing args...]: the JSON pipeline on stdout
  local out="$1"; shift
  jq -n --arg kind "$KIND" --arg list "$WORK/list" --arg out "$out" '$ARGS.positional as $sign
    | ($sign | length > 0) as $signed
    | if $kind == "lotl" then
        [{"generate-lotl": [$list]}, {"publish-lote": ([$out] + $sign)}]
      elif $kind == "tsl" then
        [{"generate": [$list]}, {"publish": ([$out] + $sign)}, {"convert-to-lote": []},
         {"publish-lote": ([$out] + $sign)}]
      else
        [{"generate-lote": [$list]},
         {"publish-lote": ([$out] + $sign + (if $signed then ["xml"] else [] end))}]
      end' --args "$@"
}

check_anchors() { # <list.json>
  [ -n "${ANCHORS:-}" ] || return 0
  local type pem want
  type="$(jq -r '.LoTE.ListAndSchemeInformation.LoTEType // empty' "$1")"
  pem="$(jq -r --arg t "$type" '.[$t] // empty' "$ANCHORS")"
  [ -n "$pem" ] || { echo "::error::$1: LoTEType '$type' is not one this deployment publishes" >&2; return 1; }
  want="$(openssl x509 -in "$pem" -outform DER | base64 -w0)"
  jq -e --arg want "$want" '[.. | objects | select(has("ServiceDigitalIdentity")) | .ServiceDigitalIdentity] as $ids
    | ($ids | length) > 0
      and all($ids[]; keys == ["X509Certificates"] and (.X509Certificates | length) > 0
              and all(.X509Certificates[]; .val == $want))' "$1" >/dev/null \
    || { echo "::error::$1: the list must name $(basename "$pem") and nothing else" >&2; return 1; }
}

seq_of() { jq -er '.LoTE.ListAndSchemeInformation.LoTESequenceNumber | numbers' "$1"; }

# Dry run, unsigned: the output name, and the anchor check before the HSM is used.
pipeline "$WORK/dry" > "$WORK/dry.json"
(cd "$WORK/dry" && tsl-tool "$WORK/dry.json") >/dev/null
shopt -s nullglob
dry=("$WORK"/dry/*.json)
[ "${#dry[@]}" = 1 ] || { echo "::error::$LIST: expected one list, the dry run wrote ${#dry[@]}" >&2; exit 1; }
base="$(basename "${dry[0]}")"
[[ $base =~ ^[A-Za-z0-9][A-Za-z0-9._-]*\.json$ ]] \
  || { echo "::error::$LIST: output name '$base' has characters a site may not serve; use letters, digits, '.', '_' and '-'" >&2; exit 1; }
check_anchors "${dry[0]}"

want="$(seq_of "${dry[0]}")"
if [ -n "$BASE_URL" ]; then
  code="$(curl -sS --proto '=https' --max-redirs 0 --retry 3 --retry-delay 2 -o "$WORK/published.json" -w '%{http_code}' "$BASE_URL$base")" \
    || { echo "::error::cannot fetch $BASE_URL$base" >&2; exit 1; }
  case "$code" in
    200)
      prev="$(seq_of "$WORK/published.json")" || { echo "::error::$BASE_URL$base has no sequence number" >&2; exit 1; }
      [ "$prev" -ge "$want" ] && want=$((prev + 1)) ;;
    404) echo "$base: not published yet, sequence number $want" ;;
    *) echo "::error::$BASE_URL$base answered HTTP $code" >&2; exit 1 ;;
  esac
fi
sed -i '/^sequenceNumber:/d' "$WORK/list/$META"
printf '\nsequenceNumber: %s\n' "$want" >> "$WORK/list/$META"

pipeline "$OUT" "$PKCS11_URI" "$PKCS11_KEY_LABEL" "$PKCS11_CERT" "$PKCS11_KEY_ID" > "$WORK/sign.json"
(cd "$OUT" && tsl-tool "$WORK/sign.json")
[ -f "$OUT/$base" ] || { echo "::error::$LIST: the signed run did not write $base" >&2; exit 1; }
check_anchors "$OUT/$base"
got="$(seq_of "$OUT/$base")"
[ "$got" = "$want" ] || { echo "::error::$base: signed sequence number $got, expected $want" >&2; exit 1; }
echo "$base ($KIND): sequence number $got"
