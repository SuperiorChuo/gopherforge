#!/bin/sh
# PostgreSQL supplies the WAL filename and destination. Incomplete .partial files are never served.
set -eu
name=$2
case "$name" in
  *.history) digits=${name%.history}; [ "${#digits}" = 8 ] || exit 1;;
  *) digits=$name; [ "${#digits}" = 24 ] || exit 1;;
esac
case "$digits" in *[!0-9A-F]*|'') exit 1;; esac
 [ -f "$1/$name" ] && [ ! -L "$1/$name" ] || exit 1
cp "$1/$name" "$3"
