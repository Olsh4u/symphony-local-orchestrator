#!/usr/bin/env bash
# Patch the pinned upstream adapter registration, exactly once.
set -euo pipefail
test "$#" = 1
file="$1"
line='    "local" => SymphonyElixir.Tracker.Local,'
anchor='    "memory" => SymphonyElixir.Tracker.Memory'
count="$(grep -Fxc "$line" "$file" || true)"
if [ "$count" = 1 ]; then exit 0; fi
test "$count" = 0
test "$(grep -Fxc "$anchor" "$file" || true)" = 1
temp="$(mktemp "${file}.XXXXXXXX")"
trap 'rm -f "$temp"' EXIT
awk -v anchor="$anchor" -v line="$line" '$0 == anchor {print line} {print}' "$file" > "$temp"
chmod 0644 "$temp"
mv "$temp" "$file"
