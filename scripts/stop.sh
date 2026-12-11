#!/usr/bin/env bash
#
# Tether teardown: stop every tether background daemon wherever it runs
# (container first, then host) and verify they are gone. Covers the Telegram
# listeners (main + coach) AND the auto-respond stand-in supervisor. Run from
# the repo root:
#
#   bash .tether/scripts/stop.sh
#
# Also invoked automatically by the poll loop when @close is honored (see
# tether_stop_background_processes in src/lib.php), so no daemon can trigger
# after the loop has closed.
#
# Note: the daemons run detached (docker exec -d in the container, or nohup on
# the host), so they do NOT stop when you close Cursor. Use this to stop them.
set -uo pipefail

TOOL_DIR="$(cd "$(dirname "$0")/.." && pwd -P)" || exit 1
if [ "$(basename "$TOOL_DIR")" = ".tether" ]; then
  ROOT="$(dirname "$TOOL_DIR")"
else
  ROOT="$TOOL_DIR"
fi
cd "$ROOT" || exit 1

APP_CONTAINER="${TETHER_APP_CONTAINER:-}"
COACH_PID_FILE="$TOOL_DIR/runtime/coach_listener.pid"

# Matches the Telegram listener ("tether system:listen", main and coach).
LISTENER_PATTERN='tether.*listen'

# Matches every background daemon: the listeners above PLUS the auto-respond
# stand-in supervisor ("tether system:auto-respond"). Deliberately does NOT
# match poll:run, so the poll loop that invokes this script on @close never
# kills itself.
DAEMON_PATTERN='tether.*(listen|auto-respond)'

# `--coach` stops ONLY the coach listener and leaves the main listener running.
# The coach listener may run in the container (preferred, always-on) or on the
# host (legacy nohup); stop both, matched by the `--role=coach` marker so the
# main listener is never touched.
if [ "${1:-}" = "--coach" ]; then
  echo "== Tether stop (coach only) =="
  stopped=0
  # Container coach listener (identified by the --role=coach marker).
  if docker ps --format '{{.Names}}' 2>/dev/null | grep -qx "$APP_CONTAINER"; then
    if docker exec "$APP_CONTAINER" bash -lc "pkill -f '$LISTENER_PATTERN.*--role=coach'" 2>/dev/null; then
      echo "Stopped coach listener in container ($APP_CONTAINER)." && stopped=1
    fi
  fi
  if [ -f "$COACH_PID_FILE" ]; then
    pid="$(cat "$COACH_PID_FILE" 2>/dev/null)"
    if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
      kill "$pid" 2>/dev/null && echo "Stopped coach listener (PID $pid)." && stopped=1
    fi
    rm -f "$COACH_PID_FILE"
  fi
  # Fallback: kill any lingering host coach-marked listener the pid file missed.
  if pgrep -f "$LISTENER_PATTERN.*--role=coach" >/dev/null 2>&1; then
    pkill -f "$LISTENER_PATTERN.*--role=coach" && echo "Stopped lingering coach listener(s)." && stopped=1
  fi
  [ "$stopped" -eq 0 ] && echo "No coach listener was running."
  exit 0
fi

echo "== Tether stop =="

if docker ps --format '{{.Names}}' 2>/dev/null | grep -qx "$APP_CONTAINER"; then
  if docker exec "$APP_CONTAINER" bash -lc "pkill -f '$DAEMON_PATTERN'" 2>/dev/null; then
    echo "Stopped daemon(s) in container ($APP_CONTAINER)."
  else
    echo "No container daemon was running."
  fi
fi

if pgrep -f "$DAEMON_PATTERN" >/dev/null 2>&1; then
  pkill -f "$DAEMON_PATTERN" && echo "Stopped host daemon(s)."
else
  echo "No host daemon was running."
fi

echo
echo "== Verify =="
docker exec "$APP_CONTAINER" bash -lc "ps -eo pid,args | grep -E '[t]ether.*(listen|auto-respond)' || echo 'container: stopped'" 2>/dev/null || true
if pgrep -f "$DAEMON_PATTERN" >/dev/null 2>&1; then
  echo "host: still running"
else
  echo "host: stopped"
fi
