#!/usr/bin/env bash
#
# Starts the server the browser checks run against, in place of the one this
# started before, so that what an address may sign in and register is whole again.
#
# The old one is waited for: it finishes its background work before it gives up
# its address, and one that is still there answers for the new one, which then
# has nowhere to listen.
#
# Usage: scripts/restart-test-server.sh BINARY   (configured by the environment)
set -euo pipefail

BINARY="$1"
PID_FILE="${BINARY}.pid"
URL="http://${BARAZA_SERVER_ADDRESS}/api/server"
# Longer than a piece of background work and the last requests may take.
PATIENCE="${PATIENCE:-90}"

if [[ -f "$PID_FILE" ]]; then
  old="$(cat "$PID_FILE")"
  kill "$old" 2>/dev/null || true
  for ((waited = 0; ; waited++)); do
    kill -0 "$old" 2>/dev/null || break
    if ((waited >= PATIENCE)); then
      echo "The old server (process $old) was still running ${PATIENCE} seconds after it was told to stop." >&2
      exit 1
    fi
    sleep 1
  done
fi

"$BINARY" >"${BINARY}.log" 2>&1 &
new=$!
echo "$new" >"$PID_FILE"
for _ in $(seq 1 30); do
  if ! kill -0 "$new" 2>/dev/null; then break; fi
  if curl -sf "$URL" >/dev/null; then exit 0; fi
  sleep 1
done
echo "The server did not start:" >&2
tail -n 20 "${BINARY}.log" >&2
exit 1
