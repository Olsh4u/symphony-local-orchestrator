# Orchestra

Orchestra (`orch`) is a minimal personal agent workflow over OpenAI Symphony, for macOS and Linux. One Go executable provides the task queue, separate plan/executor/review roles, isolated Git worktrees, and a read-only interactive terminal board. Symphony itself remains the pinned upstream Elixir runtime. No server or database is added by this wrapper.

## Quick start

Requirements: Go 1.25+, Git, mise, and an authorized Codex CLI on PATH.

Clone this repository, then run the bootstrap from its root:

```sh
git clone https://github.com/Olsh4u/symphony-local-orchestrator.git
cd symphony-local-orchestrator
./setup.sh
```

1. The script clones Symphony v0.0.3 at commit `1c0fb6c8e8ef9031a2c861e62af5f9e66cee39cb`, installs the supplied disk-backed local tracker adapter, builds Symphony, builds the Go executable, and copies the sample configuration if needed.
2. Edit the ignored `config.json`. Set absolute, canonical paths to local Git repository roots. Set the actual available role model names and efforts (inspect your account's catalog using `codex debug models`). Choose a phase timeout between 60 and 10800 seconds.
3. Run `bin/orch doctor` to check the local installation. For a command reference, run `bin/orch --help` (this also works without config).

You can install the command separately using Go's module tooling:

```sh
go install github.com/Olsh4u/symphony-local-orchestrator/cmd/orch@latest
export ORCHESTRATOR_ROOT="/absolute/path/to/symphony-local-orchestrator"
orch --version
```

The legacy `orchestrator` command and `ORCHESTRATOR_ROOT` / `ORCHESTRATOR_DATA` remain supported; setup builds both command names. The repository and Go module retain their existing names. The Go binary alone does not include the Symphony runtime or policy files; keep the bootstrapped checkout and local config. Released versions can be pinned by replacing `@latest` with a release tag.

Optional memory: set `vault` in the local config to an authorized Markdown directory. Copy `vault-tracks.example.json` to the ignored `vault-tracks.json` and adjust track→canonical note mappings. The built-in Go MCP bridge permits only visible Markdown paths, has no network/shell, and supports search, read, context, and new handoffs. Memory is disabled by default; enable only for data you are authorized to send to Codex. Local orchestration does not make Codex inference local or prevent model-provider access.

### Upgrading from the initial wrapper

Go 1.25+ is required for root-contained filesystem access used by the new vault server. Rebuild with `go build -o bin/orch ./cmd/orch` (or rerun setup). The configuration, vault track mapping, queue JSON, and handoff file formats are unchanged; no data migration is needed. Wait until your own worker is idle, stop it before replacing its binary, then restart when ready. The new binary starts its own `vault-mcp` subprocess instead of invoking an external interpreter. Old handoffs remain readable; read pagination offsets refer to redacted Unicode text.

The vault bridge accepts only visible, regular Markdown files beneath the configured root, excludes symlinks, and limits individual notes to 8 MiB. Open-root containment and append-only handoff publication are filesystem-enforced. The plan/execute roles cannot invoke the writer; review is the only role given that capability. Redaction recognizes obvious credential labels, not every possible secret. Do not authorize sensitive material you cannot share.

## CLI release archives

Use Go 1.25 or later. Run the packager from the repository root with an explicit version.

```sh
go run ./cmd/package-orch -version v1.2.3 -out /tmp/orch-release-v1.2.3
```

Use the same source, Go toolchain, and build settings to reproduce the archives. The output has four `orch_<version>_<os>_<arch>.tar.gz` archives for macOS (`darwin`) and Linux, each on `amd64` and `arm64`, with a sorted `SHA256SUMS` manifest. Each archive contains the pure Go `bin/orch`, `README.md`, `LICENSE`, and `NOTICE`.

Verify the checksums and extract the archive for your platform. This example uses Apple Silicon.

```sh
cd /tmp/orch-release-v1.2.3
shasum -a 256 -c SHA256SUMS
prefix="/tmp/Orchestra CLI"
mkdir -p "$prefix"
tar -xzf orch_v1.2.3_darwin_arm64.tar.gz -C "$prefix"
"$prefix/bin/orch" --version
"$prefix/bin/orch" --help
```

On Linux, `sha256sum -c SHA256SUMS` also verifies the archives. Help and version work in a clean prefix, and extraction preserves an existing `config.json`. Commands that operate on an installation use a bootstrapped checkout with its own configuration and the separately pinned Symphony runtime. Use `./setup.sh` as described in the quick start, and set `ORCHESTRATOR_ROOT` to that checkout when running the CLI from a separate prefix.

## Named project instances

Each named instance has an independent configured installation root, task-data directory, configured repository roots (including Git common metadata), and optional Vault. Register existing configured roots explicitly:

```sh
orch instances add demo /absolute/path/to/demo-orchestra
orch instances add side /absolute/path/to/side-orchestra /absolute/path/to/side-state
orch instances list
orch --instance demo doctor
orch demo add demo "Verify the local contract" --title "Contract check"
orch demo list
orch side board
```

The second data path is optional; the default is the installation's own `data/`. A registered name is lowercase letters/digits plus hyphen/underscore, at most 32 characters, and cannot shadow a command. The shorthand `orch <name> <command>` works only for an unambiguous public command. An unknown explicit name is an error, not a fallback to another installation. `instances list` lists only registry metadata, not queues, contexts, or task results across instances.

For a new independent installation directory, start with the public `AGENTS.md` and `config.example.json` (copy to `config.json`), edit absolute repository paths/model settings, and optionally copy `vault-tracks.example.json` to `vault-tracks.json` alongside the authorized Vault configuration. You may link the already built pinned public `upstream/` runtime from an existing bootstrapped installation rather than rebuild it. Register only after the configured repositories exist. Registration creates neither repositories nor task data and never downloads, fetches, pushes, or deletes anything.

The local owner-only registry is stored in the OS user config directory under `Orchestra/instances.json` (override with `ORCHESTRA_REGISTRY` for testing). Registry writes are atomic and its file permissions are 0600. Installation/data boundaries, configured repositories, Git common metadata and Vault paths are canonicalized, including symlink aliases and conservative macOS case-folding; overlapping paths across names are rejected. Repository/Vault ownership is frozen at registration; changes to those paths are rejected until deliberately reconfigured, rather than risking cross-instance access. Model/effort/time configuration can be edited without changing ownership. Stop active workers before changing local configuration.

An unqualified command remains the legacy local installation selected by `ORCHESTRATOR_ROOT` / `ORCHESTRATOR_DATA` (or the bootstrapped directory); it never aggregates named projects. A named command uses its registered root/data even if legacy environment variables are set. Detached workers and app-server roles inherit and verify the selected identity and paths. The board identifies the chosen name. These are distinct local configuration/state boundaries, **not an OS sandbox**: the executable, pinned runtime and Codex authentication can be shared, and model inference is still external. Keep the registry and all instance configs/state private.

## Daily use

```sh
bin/orch add demo "Implement the smallest change that fixes X" develop
bin/orch add demo "Investigate a risky migration" develop --profile deep
bin/orch add demo "Verify and fix the detailed settings contract without changing unrelated behavior" develop --title "Settings contract"
bin/orch plan demo "Design X without editing" develop
bin/orch list
bin/orch board
bin/orch show LAB-000000000000
bin/orch diff LAB-000000000000
bin/orch execute LAB-000000000000  # promote a completed plan-only task
bin/orch rework LAB-000000000000   # authorize one final extra round after changes_required
bin/orch pause LAB-000000000000
bin/orch resume LAB-000000000000
bin/orch stop
bin/orch start
```

Use optional `--title "Short name"` on `add` or `plan` to set the session label independently of the full task description (1–120 visible characters). Without it, the board derives a bounded first-line title, including for older task records. The full original description remains available via `show` and is still passed to the agents.

Replace task IDs with those returned by `add` or `plan`. The base ref defaults to local HEAD; its commit is resolved and frozen at submission. No fetch or push is performed. Each role gets the same dedicated worktree, with the base and branch checked at every launch. Planning/review are read-only; execution is workspace-write. A validated plan identifies concrete paths or narrowly scoped directory prefixes ending in `/`. The worker compares planned scope with tracked and nonignored untracked changes. The default is two total execution/review rounds (one automatic rework). If both reviews require changes, the task ends as `CHANGES REQUIRED`. The operator may explicitly authorize exactly one further round with `rework <id>`; this archives the original terminal result in `history/<id>/rework-approval.json`, checks the frozen scope and completed reports, and resumes only round three. No fourth round is possible. Blockers pause the task, leaving the worktree in place. Resume a blocker only after addressing its cause; the worker never automatically converts an incomplete executor result into a candidate. The operator alone accepts and integrates work.

A valid plan may identify potential unverified release conditions in optional release_gates; they carry forward without blocking a locally feasible plan or implying a check passed. A verified local candidate can still have unverified external or release-dependent conditions, such as a production smoke check. Executor/reviewer reports may include an optional `release_gates` array of strings, and the coordinator conservatively carries outstanding gates forward. Real local checks belong in `checks` with their observed results, never in implied release approvals. `LOCAL REVIEW` is a recommendation for human local review only: it never authorizes deployment, merging, or release. `show` and the board distinguish these unresolved conditions; the orchestrator never clears or runs them automatically. Essential unverified local behavior remains a blocker, not a release gate.

### Evidence-first verification

Every new task, including quick, uses a versioned evidence policy. Plan reports identify the behavioral contract, observed baseline/failure or explicit unavailable reason, and expected local checks. Executor reports identify the actual change kind and observations (command, pass/fail/unavailable outcome, actual result or reason). A bugfix needs red-before-green verification, or a clearly unavailable failing reproduction with an unverified release gate and passing essential local verification. Test-only corrections require concrete justification of the incorrect assertion and preserved original contract, independently checked by review. CI-policy changes include observed local negative and recovery checks. An essential local check that cannot be verified blocks the task; green pipeline status alone is not enough.

The coordinator validates required report structure, checks obvious test-only and CI-configuration paths against the reported evidence, and rejects unsupported approvals. It does not independently prove that a model's claimed command output is truthful; the read-only reviewer must inspect the actual diff and evidence, reject weakened/skipped/masked tests, and report only checks actually run. Legacy task records remain compatible. No new phases, extra automatic retries, or release/deployment permission are added.

### Adaptive task profiles

New tasks default to `auto`. The read-only planner starts with the quick budget, then identifies the smallest justified profile from concrete scope, dependencies, and local risk. Its validated `complexity` and `complexity_reason` checkpoint selects the execution and review budget once. A missing/invalid decision blocks rather than silently increasing effort. Completed plans are never rerun for escalation; subsequent rework retains the same selection. If execution discovers additional risk outside the original scope, stop and let the operator decide.

| Profile | Reasoning effort cap (each role) | Phase timeout cap |
| --- | --- | --- |
| quick | low | 180 seconds |
| standard | high | 600 seconds |
| deep | each configured role's effort | configured timeout |

Use `--profile quick`, `--profile standard`, or `--profile deep` on a new task to override auto; `plan` accepts the same option. No preset changes model slugs, skips role checks, or exceeds the configured model/effort/time ceilings. New task submissions freeze their model settings and timeout; legacy tasks without a profile retain their configured effort. `list`, `board`, and `show` report the selection.

An approval request from the pinned Symphony runtime immediately blocks the active phase instead of repeatedly retrying. No approval is granted automatically. Inspect the phase log, remove unnecessary privileged operations or arrange a permitted local alternative, then explicitly resume. Sandbox and approval policy are unchanged.

The read-only board checks for updates every second and redraws only when the frame or terminal size actually changes. Press `/` to search titles, projects or task IDs case-insensitively; type to filter live, Backspace to edit, Ctrl-U to clear, Enter to apply, or Esc to restore the preceding query. Press `f` to cycle All / Active / Review / Done / Paused, with the current filter and matching count visible. Active includes queued and executing work; Review includes an active reviewer, plan-ready and changes-required sessions; Done means completed local review, not release approval. The chosen task ID remains stable when visible, and is restored when a filter clears unless another session was explicitly selected. The default is a session overview, not a raw task dump: active sessions are listed first and selected on entry, with queued, paused and completed sessions grouped separately. Wide terminals show a compact session list beside the selected title, active-role timer, outcome and chronological local events. Narrow terminals show one session; press `s` to open the list, then Enter or `s` to return. Use j/k or Up/Down to select, g/G to jump to first/last, h/l or Left/Right to scroll, and q to exit. Press Tab or `d` to toggle the detailed PLAN → EXECUTE → REVIEW graph, model/time budgets, actual rework rounds (the third only after operator approval), and unverified release-gate reasons. The board respects `NO_COLOR`. Start/end times and duration come from supervisor-written phase traces; older runs fall back to run-directory and checkpoint timestamps, and missing timestamps are reported honestly. Last activity reflects recorded state or runtime-file modification time, never a speculative percentage or raw model/log contents. Active means the latest recorded run is active, not a health guarantee if the machine or worker disappeared. Full reports and logs remain under ignored `data/history/`; use `show <id>` for details. No token/cost telemetry estimator is included.

`AGENTS.md` is a shared policy automatically injected with the target root AGENTS.md frozen at the submitted commit. Keep project-specific guidance (stack, commands, paths, rules) in the repository's own AGENTS.md. The model receives these instructions, but they are not a substitute for operating-system isolation and a trustworthy local workspace. Do not submit repositories under an NDA unless approved for model processing. Disallow risky external connectors in the Codex profile used for these runs. Never rely on prompt text alone to prevent network or credential access.

## Architecture

```text
CLI / board
    |
    v
Local JSON task store -> coordinator
                           |
                     plan (read-only)
                           |
                    execute (write)
                           |
                    review (read-only)
                           |
                     human review
```

| Component | Responsibility |
| --- | --- |
| `cmd/orchestrator` | Thin executable entry point |
| `internal/orchestrator/config.go` | Installation root and local configuration |
| `internal/orchestrator/store.go` | Task persistence and queue transitions |
| `internal/orchestrator/git.go` | Immutable bases, worktree guards, actual diff |
| `internal/orchestrator/flow.go` | Bounded phase progression and scope verification |
| `internal/orchestrator/worker.go` | Local Symphony subprocess lifecycle and role dispatch |
| `internal/orchestrator/board.go` | Read-only terminal view |
| `internal/vault/` | Contained Markdown operations and MCP JSON-RPC stdio server |
| `upstream-adapter/` | Small local tracker adapter for pinned Symphony |

The internal package is deliberately cohesive: these files separate responsibilities, rather than introducing a service layer, repository interfaces, or additional packages that would only wrap the same state.

## Design constraints

- One worker per data directory. Named instances select separate registered root/data and repository/Vault ownership; legacy commands can choose one installation through `ORCHESTRATOR_ROOT` and `ORCHESTRATOR_DATA`. The same Go binary and pinned runtime can be reused.
- No automatic commits, fetches, pushes, merges, tags, deployment, cleanup, or deletion of worktrees. Worktree branches are `local-agent/<task-id>`; accepting a review does not deliver changes.
- No hidden dependency on an existing checkout or personal vault. The upstream runtime is fetched at the pinned release by bootstrap.
- The Go wrapper is intentionally dependency-free. The wrapper and optional Markdown MCP server are implemented in Go with the standard library; only the upstream Symphony runtime is Elixir.
- The local adapter derives from the Symphony project and is supplied with upstream Apache-2.0 LICENSE/NOTICE.

## Public project development

Use public GitHub Issues exclusively for generic improvements to this standalone library. Keep real task descriptions, project paths, internal code, local state, model logs, vault content, and credentials out of commits, issues, screenshots, and public troubleshooting. There is deliberately no GitHub adapter or real-queue synchronization. Only publish sanitized, synthetic reproductions. See [CONTRIBUTING.md](CONTRIBUTING.md) for changes and review.

## Checks

```sh
go test -v ./...
go vet ./...
mkdir -p bin
go build -o bin/orch ./cmd/orch
bin/orch --help
```

The tests use disposable local Git repositories, scripted role reports, and a temporary Markdown directory. They do not invoke live Codex or use personal/work code. To validate your own account's model and Symphony configuration, start on a disposable nonconfidential repo under your control, run a plan-only task, inspect reports, then promote it.
