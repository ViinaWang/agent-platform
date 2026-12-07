#!/usr/bin/env bash
# CI only: look for the actual mapped native top-level window. Do not rely
# on surviving a timeout as a proxy for having opened a window.
set -euo pipefail
command -v xwininfo
export GDK_BACKEND=x11
./dist/pa-desktop > evidence/window.log 2>&1 &
app_pid=$!
trap 'kill "$app_pid" 2>/dev/null || true; wait "$app_pid" 2>/dev/null || true' EXIT
for ((i=0;i<100;i++)); do
  if ! kill -0 "$app_pid" 2>/dev/null; then
    cat evidence/window.log >&2
    exit 1
  fi
  if xwininfo -name 'Personal Agent - Desktop fixture' > evidence/x11-window.txt 2>/dev/null &&
     grep -q 'Map State: IsViewable' evidence/x11-window.txt; then
    exit 0
  fi
  sleep .2
done
xwininfo -root -tree | tee evidence/x11-tree.txt >&2
cat evidence/window.log >&2
echo 'No mapped fixture window found on virtual X11 display' >&2
exit 1
