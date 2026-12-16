#!/usr/bin/env bash
# test.sh <tsl-tool>
#
# Sign a LoTE, a TSL and a LoTL with sign-list.sh and a P-384 key on SoftHSM2,
# verify every signature against the signer certificate, and check the cases
# sign-list.sh must refuse. Needs softhsm2, opensc (pkcs11-tool), xmlsec1,
# openssl, jq and python3 with cryptography.
set -euo pipefail

TOOL="$(realpath "${1:?usage: test.sh <tsl-tool>}")"
HERE="$(cd "$(dirname "$0")" && pwd)"
T="$(mktemp -d)"
trap '[ -n "${KEEP:-}" ] || rm -rf "$T"' EXIT
mkdir -p "$T/bin" "$T/tok"
ln -s "$TOOL" "$T/bin/tsl-tool"
export PATH="$T/bin:$PATH"

MODULE="${SOFTHSM2_MODULE:-$(find /usr/lib/softhsm /usr/lib/x86_64-linux-gnu/softhsm -name libsofthsm2.so 2>/dev/null | head -1)}"
printf 'directories.tokendir = %s/tok\nobjectstore.backend = file\n' "$T" > "$T/softhsm2.conf"
export SOFTHSM2_CONF="$T/softhsm2.conf"
softhsm2-util --init-token --free --label lists --pin 1234 --so-pin 5678 >/dev/null
pkcs11-tool --module "$MODULE" --token-label lists --login --pin 1234 \
  --keypairgen --key-type EC:secp384r1 --label list-key --id 0a >/dev/null 2>&1

export PKCS11_URI="pkcs11:module=$MODULE;pin=1234;token=lists" PKCS11_KEY_LABEL=list-key PKCS11_KEY_ID=0a PKCS11_PIN=1234
tsl-tool -selfsign-cert -pkcs11-uri "$PKCS11_URI" -key-label list-key -key-id 0a \
  -subject "Test list signer" -days 30 -output "$T/signer.pem" >/dev/null 2>&1
export PKCS11_CERT="file:$T/signer.pem"
"$HERE/check-signer.sh" "$T/signer.pem" 0a "$MODULE" lists list-key

pass=0
ok() { echo "ok: $*"; pass=$((pass + 1)); }
fail() { echo "FAIL: $*" >&2; exit 1; }

# Fixtures: a CA certificate the LoTE names, and one it must not.
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-384 -nodes -keyout /dev/null \
  -subj /CN=anchor -days 2 -out "$T/anchor.pem" 2>/dev/null
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-384 -nodes -keyout /dev/null \
  -subj /CN=other -days 2 -out "$T/other.pem" 2>/dev/null

L="$T/lists"
mkdir -p "$L/providers-list/entities/ca" "$L/tsl-list/providers/p" "$L/lotl-list"
cat > "$L/providers-list/scheme.yaml" <<'EOF'
operatorNames: [{language: en, value: Test operator}]
schemeName: [{language: en, value: Test WRPAC providers}]
schemeType: http://uri.etsi.org/19602/LoTEType/EUWRPACProvidersList
territory: SE
sequenceNumber: 3
distributionPoints: ["https://lists.example/providers.xml"]
EOF
cat > "$L/providers-list/entities/ca/entity.yaml" <<'EOF'
names: [{language: en, value: Test CA}]
address:
  postal: {streetAddress: Test street 1, locality: Stockholm, countryName: SE}
  electronic: ["mailto:test@example.org"]
informationURI: [{language: en, value: "https://lists.example/"}]
services:
  - serviceNames: [{language: en, value: Access certificate issuance}]
    serviceType: http://uri.etsi.org/19602/SvcType/WRPAC/Issuance
EOF
cp "$T/anchor.pem" "$L/providers-list/entities/ca/cert.pem"
cat > "$L/tsl-list/scheme.yaml" <<'EOF'
operatorNames: [{language: en, value: Test operator}]
type: http://uri.etsi.org/TrstSvc/TrustedList/TSLType/EUgeneric
territory: EU
sequenceNumber: 7
distributionPoints: ["https://lists.example/tsl.xml"]
EOF
printf 'names: [{language: en, value: Test provider}]\n' > "$L/tsl-list/providers/p/provider.yaml"
cat > "$L/lotl-list/lotl.yaml" <<'EOF'
operatorNames: [{language: en, value: Test operator}]
schemeName: [{language: en, value: Test LoTL}]
schemeType: http://uri.etsi.org/19602/LoTLType/EUListOfTrustedLists
territory: test
sequenceNumber: 2
pointers:
  - location: https://lists.example/providers.json
    schemeTerritory: SE
    schemeType: http://uri.etsi.org/19602/LoTEType/EUWRPACProvidersList
EOF

verify_jws() { # <jws> <cert> <hash>
  python3 -I - "$@" <<'EOF'
import base64, sys
from cryptography import x509
from cryptography.hazmat.primitives import hashes
from cryptography.hazmat.primitives.asymmetric import ec, utils
token, cert, hname = open(sys.argv[1]).read().strip(), sys.argv[2], sys.argv[3]
h, p, s = token.split(".")
d = lambda x: base64.urlsafe_b64decode(x + "=" * (-len(x) % 4))
sig = d(s); n = len(sig) // 2
x509.load_pem_x509_certificate(open(cert, "rb").read()).public_key().verify(
    utils.encode_dss_signature(int.from_bytes(sig[:n], "big"), int.from_bytes(sig[n:], "big")),
    f"{h}.{p}".encode(), ec.ECDSA(getattr(hashes, hname)()))
EOF
}
verify_xml() { # <xml> <id-attr>
  xmlsec1 --verify --enabled-key-data x509 --trusted-pem "$T/signer.pem" \
    --id-attr:Id "$2" --id-attr:Id SignedProperties "$1" >/dev/null 2>&1
}
seq_of() { jq -r '.LoTE.ListAndSchemeInformation.LoTESequenceNumber' "$1"; }

export PKCS11_CONFIG_ENV=SOFTHSM2_CONF KEY_ID=0a ANCHOR_URLS=
export PKCS11_MODULE="$MODULE" TOKEN_LABEL=lists KEY_LABEL=list-key PUBLISHED_URL=
check_inputs() { "$HERE/check-inputs.sh" "$L" "$1" "$T" >"$T/check.log" 2>&1; }
refuse_input() {
  if check_inputs "$T/signer.pem"; then fail "$1 accepted"; fi
  grep -q "$2" "$T/check.log" || { cat "$T/check.log"; fail "wrong refusal for $1"; }
  ok "$1 refused"
}
check_inputs "$T/signer.pem" || fail "valid inputs refused"
grep -Fx "SIGNER=$T/signer.pem" "$T/check.log" >/dev/null || fail "signer path missing"
mkdir "$T/fetch-bin"
cat > "$T/fetch-bin/curl" <<'EOF'
#!/usr/bin/env bash
while [ "$1" != -o ]; do shift; done
cp "$ANCHOR_CERT" "$2"
EOF
chmod +x "$T/fetch-bin/curl"
PATH="$T/fetch-bin:$PATH" ANCHOR_CERT="$T/anchor.pem" ANCHOR_URLS='{"type":"https://example.org/cert"}' \
  check_inputs "$T/signer.pem" || { cat "$T/check.log"; fail "HTTPS anchor refused"; }
grep -Fx "ANCHORS=$T/anchors/anchors.json" "$T/check.log" >/dev/null || fail "anchors path missing"
[ "$(jq -r '.type' "$T/anchors/anchors.json")" = "$T/anchors/1.pem" ] || fail "anchor mapping missing"
cmp "$T/anchor.pem" "$T/anchors/1.pem" || fail "fetched anchor differs"
ok "HTTPS anchor fetched and mapped"
ln -s "$T/anchor.pem" "$L/providers-list/link"
refuse_input "list symlink" "symbolic links"
rm "$L/providers-list/link"
KEY_ID=xyz refuse_input "non-hex key ID" "key-id must be hex"
PKCS11_CONFIG_ENV=OTHER refuse_input "unknown config environment" "pkcs11-config-env"
ANCHOR_URLS='{"type":"http://example.org/cert"}' refuse_input "non-HTTPS anchor" "anchors must map"
ANCHOR_URLS='["https://example.org/cert"]' refuse_input "non-object anchors" "anchors must map"
if check_inputs "$T/missing.pem"; then fail "missing signer accepted"; fi
grep -q 'is missing' "$T/check.log" || fail "wrong missing signer refusal"
ln -s "$T/signer.pem" "$T/link.pem"
if check_inputs "$T/link.pem"; then fail "symlinked signer accepted"; fi
grep -q 'is missing' "$T/check.log" || fail "wrong symlinked signer refusal"
ok "missing and symlinked signers refused"

stage="$T/stage"
mkdir "$T/empty"
if "$HERE/sign-all.sh" "$L" "$T/signer.pem" "$L" >"$T/all.log" 2>&1; then fail "lists directory accepted as stage"; fi
grep -q 'stage path overlaps' "$T/all.log" || { cat "$T/all.log"; fail "wrong lists-stage overlap refusal"; }
[ -f "$L/providers-list/scheme.yaml" ] || fail "lists-stage overlap deleted source lists"
ok "lists directory refused as stage without deleting inputs"

mkdir -p "$T/lists-parent/lists/one"
printf 'schemeName: [{language: en, value: Test}]\n' > "$T/lists-parent/lists/one/scheme.yaml"
if "$HERE/sign-all.sh" "$T/lists-parent/lists" "$T/signer.pem" "$T/lists-parent" >"$T/all.log" 2>&1; then fail "lists ancestor accepted as stage"; fi
grep -q 'stage path overlaps' "$T/all.log" || { cat "$T/all.log"; fail "wrong lists-ancestor overlap refusal"; }
[ -f "$T/lists-parent/lists/one/scheme.yaml" ] || fail "lists-ancestor overlap deleted source lists"
ok "lists ancestor refused as stage without deleting inputs"

mkdir "$T/signer-parent"
cp "$T/signer.pem" "$T/signer-parent/signer.pem"
if "$HERE/sign-all.sh" "$T/empty" "$T/signer-parent/signer.pem" "$T/signer-parent" >"$T/all.log" 2>&1; then fail "signer ancestor accepted as stage"; fi
grep -q 'stage path overlaps' "$T/all.log" || { cat "$T/all.log"; fail "wrong signer-ancestor overlap refusal"; }
[ -f "$T/signer-parent/signer.pem" ] || fail "signer-ancestor overlap deleted signer certificate"
ok "signer ancestor refused as stage without deleting certificate"

if "$HERE/sign-all.sh" "$T/empty" "$T/signer.pem" "$stage" >"$T/all.log" 2>&1; then fail "empty lists accepted"; fi
grep -q 'no lists' "$T/all.log" || { cat "$T/all.log"; fail "wrong empty lists refusal"; }
ok "empty lists refused"
for pin in '12;34' '12#34' '12?34' '12%34' $'12\00134'; do
  if PKCS11_PIN="$pin" "$HERE/sign-all.sh" "$L" "$T/signer.pem" "$stage" >"$T/all.log" 2>&1; then fail "invalid PIN accepted"; fi
  grep -q 'PKCS11_PIN holds a character' "$T/all.log" || fail "wrong PIN refusal"
done
ok "URI-breaking and control characters in PIN refused"

"$HERE/sign-all.sh" "$L" "$T/signer.pem" "$stage" >"$T/all.log" 2>&1 || { cat "$T/all.log"; fail "sign-all failed"; }
for f in providers.json providers.json.jws providers.xml tsl.json tsl.json.jws tsl.xml signer.pem; do
  [ -f "$stage/$f" ] || fail "sign-all missing $f"
done
cmp "$T/signer.pem" "$stage/signer.pem" || fail "sign-all signer differs"
verify_jws "$stage/providers.json.jws" "$stage/signer.pem" SHA384 || fail "staged LoTE signature invalid"
verify_xml "$stage/tsl.xml" TrustServiceStatusList || fail "staged TSL signature invalid"
lotl=("$stage"/*.json)
[ "${#lotl[@]}" = 3 ] || fail "sign-all did not publish three lists"
for f in "${lotl[@]}"; do
  verify_jws "$f.jws" "$stage/signer.pem" SHA384 || fail "staged signature invalid: $f"
done
ok "sign-all stages multiple signed lists and signer"

mkdir "$T/collisions"
cp -r "$L/providers-list" "$T/collisions/first"
cp -r "$L/providers-list" "$T/collisions/second"
if "$HERE/sign-all.sh" "$T/collisions" "$T/signer.pem" "$stage" >"$T/all.log" 2>&1; then fail "duplicate output accepted"; fi
grep -q 'both publish' "$T/all.log" || { cat "$T/all.log"; fail "wrong collision refusal"; }
ok "duplicate output refused"

# A stubbed list publisher exercises the reserved signer.pem name.
mkdir "$T/stubs"
cp "$HERE/sign-all.sh" "$T/stubs/"
cp "$HERE/check-signer.sh" "$HERE/hsm-audit-drain.sh" "$T/stubs/"
cat > "$T/stubs/sign-list.sh" <<'EOF'
#!/usr/bin/env bash
touch "$2/signer.pem"
EOF
chmod +x "$T/stubs/sign-list.sh"
rm -rf "$T/collisions/second"
if "$T/stubs/sign-all.sh" "$T/collisions" "$T/signer.pem" "$stage" >"$T/all.log" 2>&1; then fail "signer.pem output accepted"; fi
grep -q 'publishes signer.pem' "$T/all.log" || { cat "$T/all.log"; fail "wrong signer.pem refusal"; }
ok "reserved signer.pem output refused"

printf '{"http://uri.etsi.org/19602/LoTEType/EUWRPACProvidersList":"%s"}' "$T/anchor.pem" > "$T/anchors.json"

# LoTE, with anchors.
o="$T/out-lote"; mkdir "$o"
ANCHORS="$T/anchors.json" "$HERE/sign-list.sh" "$L/providers-list" "$o" >"$T/lote.log" 2>&1 || { cat "$T/lote.log"; fail "LoTE did not sign"; }
[ "$(seq_of "$o/providers.json")" = 3 ] || fail "LoTE sequence $(seq_of "$o/providers.json"), want 3"
verify_jws "$o/providers.json.jws" "$T/signer.pem" SHA384 || fail "LoTE JWS does not verify"
grep -q 'xmldsig-more#ecdsa-sha384' "$o/providers.xml" || fail "LoTE XML is not ecdsa-sha384"
verify_xml "$o/providers.xml" ListOfTrustedEntities || fail "LoTE XML does not verify"
ok "LoTE signed (ES384, ecdsa-sha384), sequence kept, anchors pass"

# TSL: the XML is the TSL's, the converted LoTE has the same sequence number.
o="$T/out-tsl"; mkdir "$o"
"$HERE/sign-list.sh" "$L/tsl-list" "$o" >/dev/null 2>&1 || fail "TSL did not sign"
grep -q '<TSLSequenceNumber>7</TSLSequenceNumber>' "$o/tsl.xml" || fail "TSL XML lacks sequence number 7"
verify_xml "$o/tsl.xml" TrustServiceStatusList || fail "TSL XML does not verify"
[ "$(seq_of "$o/tsl.json")" = 7 ] || fail "converted LoTE sequence $(seq_of "$o/tsl.json"), want 7"
verify_jws "$o/tsl.json.jws" "$T/signer.pem" SHA384 || fail "TSL's LoTE JWS does not verify"
ok "TSL signed, its XML kept, sequence 7 in TSL and LoTE"

# LoTL.
o="$T/out-lotl"; mkdir "$o"
"$HERE/sign-list.sh" "$L/lotl-list" "$o" >/dev/null 2>&1 || fail "LoTL did not sign"
lotl=("$o"/*.json)
[ "$(seq_of "${lotl[0]}")" = 2 ] || fail "LoTL sequence $(seq_of "${lotl[0]}"), want 2"
verify_jws "${lotl[0]}.jws" "$T/signer.pem" SHA384 || fail "LoTL JWS does not verify"
ok "LoTL signed"

# Refused: a list naming another certificate, and a list type not in the anchors.
cp "$T/other.pem" "$L/providers-list/entities/ca/cert.pem"
o="$T/out-wrong"; mkdir "$o"
if ANCHORS="$T/anchors.json" "$HERE/sign-list.sh" "$L/providers-list" "$o" >/dev/null 2>&1; then fail "a list naming another certificate signed"; fi
[ -z "$(ls -A "$o")" ] || fail "a refused list left output"
ok "a list naming another certificate is refused before signing"
o="$T/out-type"; mkdir "$o"
if ANCHORS="$T/anchors.json" "$HERE/sign-list.sh" "$L/tsl-list" "$o" >/dev/null 2>&1; then fail "a list type outside the anchors signed"; fi
ok "a list type outside the anchors is refused"

# Refused: a published base URL that is not https.
o="$T/out-url"; mkdir "$o"
if "$HERE/sign-list.sh" "$L/lotl-list" "$o" "http://lists.example/" >/dev/null 2>&1; then fail "an http base URL was accepted"; fi
ok "a non-https published URL is refused"

# The signer check refuses a certificate of another key.
if "$HERE/check-signer.sh" "$T/anchor.pem" 0a "$MODULE" lists list-key >/dev/null 2>&1; then fail "check-signer accepted another key's certificate"; fi
ok "check-signer refuses another key's certificate"

echo "$pass checks passed"
