# Contributing

Keep the coordinator boring, predictable, and local-first. Start from a small issue stating the problem, expected behavior, and acceptance checks; include only a sanitized reproduction. Do not post organizational code, actual queue contents, model output, local paths, secrets, or vault notes.

## Local development

- Use Go 1.25 or newer. All wrapper and vault tests run with Go.
- Create a branch from current `main`, address one issue, and follow the repository's [AGENTS.md](AGENTS.md).
- Keep the Go wrapper dependency-free unless a concrete requirement cannot be implemented reasonably with the standard library. Avoid unrelated refactors.
- Run `gofmt -w cmd internal`, `go test ./...`, `go vet ./...`, and `go build -o bin/orch ./cmd/orch`.
- Use synthetic repositories and a fake runtime for automated tests. The full Symphony bootstrap and networked Codex integration are separate manual checks, only against authorized nonconfidential test data.
- A pull request should reference its issue, explain the observable change, and list actual test results and known limitations. Preserve local policy and human delivery boundaries. Review before merging.

The primary Go command lives in `cmd/orch` (with the compatible `cmd/orchestrator` entry point); implementation and tests live in `internal/orchestrator`. Upstream Symphony stays pinned and is not vendored. Generated binaries, runtime state, local configuration, and the upstream checkout must remain ignored.
