#!/usr/bin/env bash
# hsm-audit-drain.sh [step-name]
#
# Read the YubiHSM audit log into a file and mark the entries consumed.
#
# A YubiHSM with force-audit refuses every operation once its 62-entry log
# buffer is full and unread, so the trust-lists workflow runs this before each
# list it signs and once at the end. Entries are appended to
# $YUBIHSM_AUDIT_DIR/audit.log, a directory of the signer host instance, so
# the log outlives the job.
#
# The PIN is PKCS11_PIN: 4 hex digits of the auth key ID, then the password.
# The auth key needs get-log-entries. Without a YubiHSM configuration
# (YUBIHSM_PKCS11_CONF naming a connector) there is nothing to drain.
set -euo pipefail

CONF="${YUBIHSM_PKCS11_CONF:-}"
CONNECTOR=""
[[ -n $CONF && -r $CONF ]] && CONNECTOR=$(sed -n 's/^connector *= *//p' "$CONF" | head -1)
if [[ -z $CONNECTOR ]] || ! command -v yubihsm-shell >/dev/null; then
  echo "HSM audit log: no YubiHSM configured, skipped"
  exit 0
fi

PIN="${PKCS11_PIN:?PKCS11_PIN is not set}"
[[ $PIN =~ ^[0-9a-fA-F]{4}. ]] || { echo "PKCS11_PIN must start with the 4 hex digits of the auth key ID" >&2; exit 1; }
YS=(yubihsm-shell -C "$CONNECTOR" --authkey "$((16#${PIN:0:4}))" -p "${PIN:4}")

DIR="${YUBIHSM_AUDIT_DIR:-${RUNNER_TEMP:-/tmp}}"
mkdir -p "$DIR"
LOG="$DIR/audit.log"

TMP=$(mktemp)
trap 'rm -f "$TMP"' EXIT
if ! "${YS[@]}" -a get-logs > "$TMP" 2>&1; then
  grep -v -- "${PIN:4}" "$TMP" >&2 || true
  exit 1
fi

LAST=$(sed -n 's/^item: *\([0-9][0-9]*\) .*/\1/p' "$TMP" | tail -1)
if [[ -z $LAST ]]; then
  echo "HSM audit log: nothing new"
  exit 0
fi
{ echo "# $(date -u +%FT%TZ) run=${GITHUB_RUN_ID:-manual} repo=${GITHUB_REPOSITORY:-} sha=${GITHUB_SHA:-} step=${1:-}"; grep '^item:' "$TMP"; } >> "$LOG"
"${YS[@]}" -a set-log-index --log-index="$LAST" > /dev/null
echo "HSM audit log: $(grep -c '^item:' "$TMP") entries up to $LAST written to $LOG"
