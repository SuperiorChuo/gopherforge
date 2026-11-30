#!/usr/bin/env bash
# Source from an entry point after setting ROOT; re-exec once under a real flock.
# Nested calls validate and reuse the inherited descriptor, so they cannot self-lock.
gak_require_lock() {
  local scope="$1"
  shift
  if python3 "$ROOT/scripts/deploy-lock.py" check "$scope" "$ROOT"; then
    return 0
  fi
  exec python3 "$ROOT/scripts/deploy-lock.py" run "$scope" "$ROOT" bash "$ROOT/scripts/${0##*/}" "$@"
}
