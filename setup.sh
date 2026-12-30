#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
for x in git go mise python3 codex; do command -v "$x" >/dev/null || { echo "Missing: $x"; exit 1; }; done
if [ ! -d upstream/.git ]; then
  git clone --depth 1 --branch v0.0.3 https://github.com/openai/symphony upstream
fi
test "$(git -C upstream rev-parse HEAD)" = "1c0fb6c8e8ef9031a2c861e62af5f9e66cee39cb"
cp upstream-adapter/local.ex upstream/elixir/lib/symphony_elixir/tracker/local.ex
python3 - <<'PY'
from pathlib import Path
p = Path("upstream/elixir/lib/symphony_elixir/tracker.ex")
s = p.read_text()
line = '    "local" => SymphonyElixir.Tracker.Local,'
if line not in s:
    original = '    "memory" => SymphonyElixir.Tracker.Memory'
    assert s.count(original) == 1
    p.write_text(s.replace(original, line + "\n" + original))
PY
(cd upstream/elixir; mise trust; mise install; mise exec -- mix local.hex --force; mise exec -- mix local.rebar --force; mise exec -- mix setup; mise exec -- mix build)
mkdir -p bin
go build -o bin/orchestrator ./cmd/orchestrator
test -e config.json || cp config.example.json config.json
echo "Edit config.json, then bin/orchestrator doctor."
