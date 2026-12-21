#!/usr/bin/env bash
# Tests for check-reported.sh. Run from the repository root.
set -euo pipefail
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
failed=0

expect() { # name, wanted exit code, Hookline URL, status, state
  echo "$4" > "$dir/status.json"
  echo "$5" > "$dir/state.json"
  local code=0
  PULSE_HOOKLINE_URL=$3 deploy/check-reported.sh "$dir/status.json" "$dir/state.json" > /dev/null || code=$?
  if [ "$code" -eq "$2" ]; then echo "ok: $1"; else echo "FAIL: $1: exit $code, want $2"; failed=1; fi
}

all_up='{"targets":[{"name":"A","state":"up"},{"name":"B","state":"degraded"}]}'
one_down='{"targets":[{"name":"A","state":"up"},{"name":"B","state":"down"}]}'
expect "no alerts set up, nothing down" 0 "" "$all_up" '{"pending_alerts":null}'
expect "no alerts set up, one down" 1 "" "$one_down" '{"pending_alerts":null}'
expect "one down, alert delivered" 0 https://hookline.test "$one_down" '{"pending_alerts":[]}'
expect "one down, alert stuck" 1 https://hookline.test "$one_down" '{"pending_alerts":[{"id":"1"}]}'
expect "an unreadable status is not a pass" 5 "" "{}" "{}"
exit "$failed"
