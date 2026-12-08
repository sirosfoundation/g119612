#!/usr/bin/env bash
# check-signer.sh <signer.pem> <key-id-hex> <pkcs11-module> <token-label> <key-label>
#
# Refuse to sign when the signer certificate does not hold the public key of
# the HSM key that signs. A mismatch still signs, and every published list
# then verifies against nothing.
#
# With a YubiHSM configuration (YUBIHSM_PKCS11_CONF naming a connector) the
# key is read with yubihsm-shell, as pkcs11-tool crashes on the YubiHSM
# module; otherwise with pkcs11-tool (SoftHSM2). The PIN is PKCS11_PIN.
set -euo pipefail

CERT="${1:?usage: check-signer.sh <signer.pem> <key-id-hex> <module> <token> <key-label>}"
KEY_ID="${2:?key id missing}"
PIN="${PKCS11_PIN:?PKCS11_PIN is not set}"

WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

CONF="${YUBIHSM_PKCS11_CONF:-}"
CONNECTOR=""
[[ -n $CONF && -r $CONF ]] && CONNECTOR=$(sed -n 's/^connector *= *//p' "$CONF" | head -1)

if [[ -n $CONNECTOR ]]; then
  [[ $PIN =~ ^[0-9a-fA-F]{4}. ]] || { echo "PKCS11_PIN must start with the 4 hex digits of the auth key ID" >&2; exit 1; }
  if ! yubihsm-shell -C "$CONNECTOR" --authkey "$((16#${PIN:0:4}))" -p "${PIN:4}" \
      -a get-public-key -i "$((16#$KEY_ID))" --outformat PEM > "$WORK/key.pem" 2> "$WORK/err"; then
    grep -v -- "${PIN:4}" "$WORK/err" >&2 || true
    echo "::error::cannot read the public key of HSM key 0x$KEY_ID" >&2
    exit 1
  fi
  KEY_IN=(-pubin -in "$WORK/key.pem")
else
  MODULE="${3:?pkcs11 module missing}" TOKEN="${4:?token label missing}" LABEL="${5:?key label missing}"
  command -v pkcs11-tool >/dev/null || { echo "::error::pkcs11-tool is not installed" >&2; exit 1; }
  pkcs11-tool --module "$MODULE" --token-label "$TOKEN" --login --pin "$PIN" \
    --read-object --type pubkey --label "$LABEL" -o "$WORK/key.der" >/dev/null 2>&1 \
    || { echo "::error::cannot read the public key of '$LABEL'" >&2; exit 1; }
  KEY_IN=(-pubin -inform DER -in "$WORK/key.der")
fi

openssl pkey "${KEY_IN[@]}" -pubout -outform DER > "$WORK/from-key.der"
openssl x509 -in "$CERT" -pubkey -noout | openssl pkey -pubin -pubout -outform DER > "$WORK/from-cert.der"

if ! cmp -s "$WORK/from-key.der" "$WORK/from-cert.der"; then
  echo "::error::$CERT does not belong to HSM key 0x$KEY_ID: lists signed now would verify against nothing" >&2
  exit 1
fi
echo "Signer certificate matches HSM key 0x$KEY_ID."
