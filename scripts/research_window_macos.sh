#!/bin/sh
# Launch only the measurement reader with an empty environment and a
# restricted macOS profile. Use a separate sandbox for the client.
set -eu
[ "$#" -eq 3 ] || [ "$#" -eq 4 ] || {
    echo 'Usage: research_window_macos.sh EXECUTABLE VIEW DIGEST [list_areas|read_window]' >&2
    exit 2
}
[ -x /usr/bin/sandbox-exec ] || { echo 'macOS sandbox unavailable' >&2; exit 1; }
[ -f "$1" ] && [ -x "$1" ] && [ ! -L "$1" ] && [ ! -L "$2" ] || exit 1
export CDPATH=''
tool=$(cd -P "$(dirname "$1")" && pwd -P)/$(basename "$1")
cd -P "$2"
shift 2
exec /usr/bin/env -i /usr/bin/sandbox-exec -D TOOL="$tool" -D VIEW="$(pwd -P)" -p '
(version 1)
(deny default)
(import "dyld-support.sb")
(allow process-exec* (literal (param "TOOL")))
(allow sysctl-read)
(allow file-read* (literal (param "TOOL")) (subpath (param "VIEW"))
    (subpath "/usr/lib") (subpath "/System/Library")
    (literal "/dev/urandom") (literal "/dev/null"))
' "$tool" "$@"
