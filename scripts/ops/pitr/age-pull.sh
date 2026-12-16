#!/usr/bin/env bash
# Run on the existing age receiver; store authenticated ciphertext, never a plaintext archive.
set -euo pipefail
umask 077
(( $# == 5 )) || { echo 'usage: age-pull.sh SSH_ALIAS ABS_REMOTE_EXPORT_WRAPPER BASE_ID AGE_IDENTITY PRIVATE_DEST' >&2; exit 2; }
host=$1; wrapper=$2; base=$3; identity=$4; dest=$5
[[ $host =~ ^[A-Za-z0-9][A-Za-z0-9@_.-]*$ && $wrapper =~ ^/[A-Za-z0-9._/-]+$ && $wrapper != *'/../'* && $base =~ ^base-[0-9]{8}T[0-9]{6}Z-[A-Za-z0-9]{6,12}$ ]] || { echo 'invalid SSH alias, wrapper or base ID' >&2; exit 2; }
mode() { stat -c %a "$1" 2>/dev/null || stat -f %Lp "$1"; }
[[ -d $dest && -O $dest && ! -L $dest && $(mode "$dest") == 700 ]] || { echo 'unsafe ciphertext destination' >&2; exit 2; }
[[ -f $identity && -O $identity && ! -L $identity && ( $(mode "$identity") == 600 || $(mode "$identity") == 400 ) ]] || { echo 'unsafe age identity file' >&2; exit 2; }
age=${AGE_BIN:-age}; keygen=${AGE_KEYGEN_BIN:-age-keygen}
recipient=$("$keygen" -y "$identity")
stage=$(mktemp "$dest/.pitr-age.XXXXXXXX"); trap 'rm -f -- "$stage"' EXIT
ssh -n -T -oBatchMode=yes -oStrictHostKeyChecking=yes -oConnectTimeout=15 -oServerAliveInterval=20 -oServerAliveCountMax=3 \
  "$host" "$wrapper $base" | "$age" -r "$recipient" > "$stage"
# Complete decryption authenticates the full stream. Tar must contain the requested verified base and WAL.
"$age" -d -i "$identity" "$stage" | tar -tf - | awk -v base="$base" '
  $0=="cluster"{c=1}
  $0=="bases/"base"/backup_manifest"{m=1}
  $0=="bases/"base"/base.tar"{b=1}
  $0=="bases/"base"/pg_wal.tar"{p=1}
  /^wal\/[0-9A-F]+$/ && length($0)==28{w=1}
  END{exit !(c && m && b && p && w)}'
if command -v sha256sum >/dev/null; then sum=$(sha256sum "$stage"); else sum=$(shasum -a 256 "$stage"); fi
digest=${sum%% *}; final="$dest/$base-$(date -u +%Y%m%dT%H%M%SZ)-$digest.tar.age"
ln "$stage" "$final"; printf '%s\n' "$final"
