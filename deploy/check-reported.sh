#!/usr/bin/env bash
# Fails if something is wrong that nobody has been told about. A failed scheduled job
# makes GitHub send an email, which covers what Hookline cannot: having no alerts set
# up, and Hookline itself being down.
#
#   PULSE_HOOKLINE_URL=... deploy/check-reported.sh site/status.json state/pulse.json
set -euo pipefail
status_file=$1 state_file=$2

if [ -z "${PULSE_HOOKLINE_URL:-}" ]; then
  down=$(jq -r '[.targets[] | select(.state == "down") | .name] | join(", ")' "$status_file")
  if [ -n "$down" ]; then
    echo "::error::Down: $down"
    exit 1
  fi
else
  unsent=$(jq '.pending_alerts // [] | length' "$state_file")
  if [ "$unsent" -gt 0 ]; then
    echo "::error::$unsent alerts could not be sent"
    exit 1
  fi
fi
