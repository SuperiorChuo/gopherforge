#!/bin/bash
# Run once as the Mac user. The LaunchAgent needs no source checkout or Go at runtime.
set -euo pipefail
umask 077
[[ $(uname -s) == Darwin && $(id -u) != 0 ]] || exit 2
host=${1:?usage: install-pg-pull-macos.sh user@host [age-bin-dir]}
root="$HOME/Library/Application Support/GoAdminKit/pg-pull"
key="$HOME/.config/gak-backup/identity.agekey"
label=com.gak.pg-pull
domain=gui/$(id -u)
plist="$HOME/Library/LaunchAgents/$label.plist"
mkdir -p "$root/archives" "$(dirname "$key")" "$(dirname "$plist")"
chmod 700 "$root" "$root/archives" "$(dirname "$key")"
if [ -n "${2:-}" ]; then
  install -m 700 "$2/age" "$2/age-keygen" "$root/"
else
  GOBIN="$root" go install filippo.io/age/cmd/age@v1.2.1 filippo.io/age/cmd/age-keygen@v1.2.1
fi
if [[ ! -e "$key" ]]; then
  if compgen -G "$root/archives/*.age" >/dev/null; then
    echo 'Restore the previous identity before reinstalling.' >&2
    exit 1
  fi
  "$root/age-keygen" -o "$key" 2>/dev/null
fi
chmod 600 "$key"
"$root/age-keygen" -y "$key" >/dev/null
install -m 700 "$(dirname "$0")/pg-pull.py" "$root/pg-pull.py"
/usr/bin/python3 - "$root" "$host" "$key" "$label" "$plist" <<'PY'
import sys, plistlib
root, host, key, label, path = sys.argv[1:]
with open(path, 'wb') as f:
    plistlib.dump(dict(Label=label, ProgramArguments=['/usr/bin/python3','-B', root+'/pg-pull.py',
          host, key, root+'/archives'], StartCalendarInterval=dict(Hour=4, Minute=15),
          RunAtLoad=True, StartInterval=21600, ProcessType='Background',
          StandardOutPath=root+'/pull.log', StandardErrorPath=root+'/pull.log'), f)
PY
plutil -lint "$plist"
if launchctl print "$domain/$label" >/dev/null 2>&1; then
  launchctl bootout "$domain/$label"
fi
launchctl bootstrap "$domain" "$plist"
