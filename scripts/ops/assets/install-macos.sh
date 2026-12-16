#!/bin/bash
# Reuse the existing local age installation and identity, never copy the key to the server.
set -euo pipefail
umask 077
[[ $(uname -s) == Darwin && $(id -u) != 0 ]] || exit 2
host=${1:?run install-macos.sh user@server}
[[ $host =~ ^[A-Za-z0-9_][A-Za-z0-9_@.-]*$ ]] || exit 2
base="$HOME/Library/Application Support/GoAdminKit"
root="$base/asset-pull"
key="$HOME/.config/gak-backup/identity.agekey"
label=com.gak.asset-pull
domain=gui/$(id -u)
plist="$HOME/Library/LaunchAgents/$label.plist"
for bin in age age-keygen; do test -x "$base/pg-pull/$bin"; done
test -s "$key"
"$base/pg-pull/age-keygen" -y "$key" > /dev/null
for item in "$root" "$root/archives" "$root/pull.py" "$plist"; do [[ ! -L "$item" ]] || exit 1; done
mkdir -p "$root/archives" "$(dirname "$plist")"
chmod 700 "$root" "$root/archives"
src=$(cd -P "$(dirname "$0")" && pwd)
# Verify the receiver and export helper before changing a working LaunchAgent.
# On the first install verify the previously staged snapshot if one was already taken.
/usr/bin/python3 -B "$src/pull.py" "$host" --if-due
install -m 700 "$src/pull.py" "$root/pull.py.new"
mv "$root/pull.py.new" "$root/pull.py"
/usr/bin/python3 - "$root" "$host" "$label" "$plist" <<'PY'
import os,plistlib,sys,tempfile
root,host,label,path=sys.argv[1:]
with tempfile.NamedTemporaryFile(dir=os.path.dirname(path),delete=False) as f:
    plistlib.dump(dict(Label=label,ProgramArguments=["/usr/bin/python3","-B",root+"/pull.py",host,"--if-due"],
        RunAtLoad=True,StartCalendarInterval=dict(Hour=4,Minute=45),StartInterval=21600,
        ProcessType="Background",StandardOutPath=root+"/pull.log",StandardErrorPath=root+"/pull.log"),f)
os.replace(f.name,path)
PY
plutil -lint "$plist"
if launchctl print "$domain/$label" >/dev/null 2>&1;then launchctl bootout "$domain/$label";fi
launchctl bootstrap "$domain" "$plist"
