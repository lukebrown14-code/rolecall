#!/bin/sh
# Open the refined Daybook prototype and its report.
# usage: design/approved/daybook/run.sh [PORT]     Stop with Ctrl+C.
cd "$(dirname "$0")/../../.." || exit 1
port=${1:-4700}; at="http://127.0.0.1:$port/design/approved/daybook"
command -v python3 >/dev/null || { echo "This needs Python 3."; exit 1; }
echo; echo "Prototype:     $at/index.html"; echo "Report:        $at/report/index.html"; echo "Design system: $at/design-system/index.html"; echo "Stop with Ctrl+C."; echo
exec python3 -m http.server "$port" --bind 127.0.0.1 >/dev/null
