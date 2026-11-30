#!/usr/bin/env bash
# Fail when a binary needs more than the baseline x86-64 instruction set.
#
# The signer hosts that run tsl-tool have baseline CPUs. The glibc loader refuses a binary whose
# GNU property note lists x86-64-v2 or higher ("CPU ISA level is lower than required"), so a
# release binary has to list x86-64-baseline only.
set -euo pipefail

binary="${1:?usage: check-baseline-isa.sh <binary>}"

needed=$(readelf -n "$binary" | grep -o 'x86 ISA needed: .*' || true)
echo "${binary}: ${needed:-no x86 ISA note (baseline)}"

if grep -Eq 'x86-64-v[2-9]' <<<"$needed"; then
  echo "::error::${binary} needs more than baseline x86-64 (${needed}); build it on ubuntu-24.04" >&2
  exit 1
fi
