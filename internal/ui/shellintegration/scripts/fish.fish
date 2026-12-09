function _ohtty_prompt --on-event fish_prompt
    set -l path (string escape --style=url -- "$PWD")
    set path (string replace -ai '%2F' '/' -- "$path")
    printf '\033]7;file://%s\007\033]133;A\007\033]133;B\007' "$path"
    if set -q OHTTY_RECOVERY_COMMAND
        commandline -r -- "$OHTTY_RECOVERY_COMMAND"
    else if set -q OHSSH_RECOVERY_COMMAND
        commandline -r -- "$OHSSH_RECOVERY_COMMAND"
    end
    set -e OHTTY_RECOVERY_COMMAND
    set -e OHSSH_RECOVERY_COMMAND
end
function _ohtty_preexec --on-event fish_preexec
    set -l line (string replace -a '\\' '\\\\' -- "$argv[1]")
    set line (string replace -a ';' '\x3b' -- "$line")
    printf '\033]633;E;%s\007\033]133;C\007' "$line"
end
function _ohtty_postexec --on-event fish_postexec
    printf '\033]133;D;%d\007' $status
end
