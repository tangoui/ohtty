#!/bin/sh
set -eu

if [ "$#" -eq 3 ] && [ "$1" = "--applications-dir" ]; then
    applications=$2
    source_app=$3
elif [ "$#" -eq 1 ]; then
    applications=/Applications
    source_app=$1
else
    printf '%s\n' 'Usage: install-rename.sh [--applications-dir DIR] OHTTY_APP' >&2
    exit 2
fi

applications=$(cd "$applications" && pwd -P)
source_app=$(cd "$source_app" && pwd -P)
current="$applications/ohtty.app"
legacy="$applications/ohssh.app"
executable="$current/Contents/MacOS/ohtty"
helper="$current/Contents/Helpers/ohtty.app/Contents/MacOS/ohtty"

if [ "$(/usr/bin/plutil -extract CFBundleIdentifier raw "$source_app/Contents/Info.plist")" != com.ohtty.desktop ]; then
    printf '%s\n' 'Expected ohtty.app with bundle identifier com.ohtty.desktop' >&2
    exit 1
fi
if /bin/ps -axww -o command= | /usr/bin/awk -v exe="$legacy/Contents/MacOS/ohssh" '
    $0 == exe || index($0, exe " window") == 1 || index($0, exe " -") == 1 { found=1 }
    END { exit !found }
'; then
    printf '%s\n' 'Close the old window app with Cmd-Q before upgrading. Keep its menu-bar daemon running.' >&2
    exit 1
fi

if [ ! -e "$current" ]; then
    stage=$(/usr/bin/mktemp -d "$applications/.ohtty-install.XXXXXX")
    trap '/bin/rm -rf "$stage"' EXIT HUP INT TERM
    /usr/bin/ditto "$source_app" "$stage/ohtty.app"
    /bin/mv -n "$stage/ohtty.app" "$current"
fi
if ! /usr/bin/cmp -s "$source_app/Contents/MacOS/ohtty" "$executable"; then
    printf '%s\n' 'A different ohtty build already occupies the destination.' >&2
    exit 1
fi

launch_log=$(/usr/bin/mktemp -t ohtty-rename)
launch_label=com.ohtty.desktop.daemon
launch_target="gui/$(/usr/bin/id -u)/$launch_label"
login_plist="$HOME/Library/LaunchAgents/$launch_label.plist"
registered_helper=$(/usr/bin/plutil -extract ProgramArguments.0 raw "$login_plist" 2>/dev/null || :)
if [ "$applications" = /Applications ] && [ "$registered_helper" = "$helper" ] &&
    /bin/launchctl kickstart "$launch_target" >"$launch_log" 2>&1 && "$executable" wait-daemon; then
    :
else
    /usr/bin/nohup "$executable" exec-clean "$helper" daemon </dev/null >>"$launch_log" 2>&1 &
    if ! "$executable" wait-daemon; then
        printf '后台日志保存在 %s\n' "$launch_log" >&2
        exit 1
    fi
fi
/bin/rm -f "$launch_log"
"$executable" install-compat "$applications"
printf '已安装 %s\n' "$current"
