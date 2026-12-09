#!/bin/sh
if [ -n "${OHTTY_HOOK_EXECUTABLE:-}" ]; then
    OHTTY_HOOK_SOURCE=launch "$OHTTY_HOOK_EXECUTABLE" notify claude >/dev/null 2>&1
fi
exit 0
