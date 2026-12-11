#!/usr/bin/env bash
#
# Block until the tether channel changes in a way that matters (a new message,
# a task or question update), then print the inbox. Read flags, heartbeats and
# timestamps are ignored, so the wait does not wake for them. No fixed cadence:
# it returns as soon as the content changes, or after MAX seconds with nothing
# new (exit 2).
#
# Usage, from the project root:
#   bash /path/to/any-loop/scripts/wait.sh [max_seconds]
# Env overrides: TETHER_ROOT (project root), TETHER_CHANNEL (channel file, default
# .tether/tether.json), TETHER_INBOX_CMD (command that prints the inbox).
#
set -uo pipefail

cd "${TETHER_ROOT:-$PWD}" || exit 1

MAX="${1:-540}"
export TETHER_CHANNEL_PATH="${TETHER_CHANNEL:-.tether/tether.json}"

signature() {
  php -r '$d = json_decode((string) @file_get_contents(getenv("TETHER_CHANNEL_PATH")), true);
    if (! is_array($d)) { echo "invalid"; exit; }
    // Only what matters to the agent: message ids, task states, question ids, status.
    // Read flags, agent heartbeats and timestamps are ignored so they cannot wake the wait.
    $msgs = array_values(array_unique(array_map(fn ($m) => (string) ($m["id"] ?? ""), $d["user_communications"] ?? [])));
    sort($msgs);
    $tasks = array_map(fn ($t) => [$t["id"] ?? "", $t["status"] ?? ""], $d["tasks"] ?? []);
    $qs = array_map(fn ($q) => (string) ($q["id"] ?? ""), $d["questions_for_user"] ?? []);
    echo md5(json_encode([$msgs, $tasks, $qs, $d["status"] ?? ""]));' 2>/dev/null
}

base="$(signature)"
elapsed=0
while :; do
  cur="$(signature)"
  # A half-written file (listener mid-write) reads as invalid: not a change.
  if [ "$cur" != "$base" ] && [ "$cur" != "invalid" ]; then
    # Debounce: the listener sometimes rewrites the file with a transient empty
    # message list. Only a change that holds for 2 s counts.
    sleep 2
    if [ "$(signature)" = "$cur" ]; then
      break
    fi
  fi
  if [ "$elapsed" -ge $((MAX * 2)) ]; then
    echo '{"ok":true,"changed":false,"timeout_s":'"$MAX"'}'
    exit 2
  fi
  sleep 0.5
  elapsed=$((elapsed + 1))
done

echo '{"ok":true,"changed":true}'
exec ${TETHER_INBOX_CMD:-php .tether/tether inbox:read --json}
