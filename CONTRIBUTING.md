# Contributing

Thanks for your interest in contributing. This project is part of an active development portfolio; APIs and behavior may change between releases. Issues and PRs are welcome.

## Find and claim work

- **Start here:** [good first issues](https://github.com/neul-labs/m9m/issues?q=is%3Aissue+is%3Aopen+label%3A%22good+first+issue%22). Each one says why it matters, which files to change and what "Done when" means, including the test to add. Larger work is under [help wanted](https://github.com/neul-labs/m9m/issues?q=is%3Aissue+is%3Aopen+label%3A%22help+wanted%22).
- Most m9m work is n8n compatibility: a missing n8n node, a node parameter m9m ignores, an expression that evaluates differently, or an exported n8n workflow that does not import. These issues carry `track: workflow-automation`. If you use n8n, you already know what "correct" looks like.
- `agent-ready` means the issue alone is enough context for a coding agent (or for a person who likes a precise brief).
- **To claim an issue, comment "I'd like to take this".** It is yours once you comment and nobody else has claimed it. If there is no pull request or update within 7 days, the issue is released and someone else may pick it up; just comment again if you need more time.
- One issue per pull request, linked with `Fixes #N`. Small pull requests are reviewed and merged fastest.
- Run what CI runs before you push: `gofmt -l .` (must print nothing), `go vet ./...`, `go test ./...` (CI adds `-race`), and `npm --prefix web run build` if you touched `web/`.
- New behaviour needs a test. Bug fixes need a test that failed before the fix. For n8n compatibility, add the smallest exported n8n workflow JSON that shows the behaviour as a test fixture.
- Your merged pull requests count towards a profile on [Neul Labs talent](https://github.com/neul-labs/talent), the directory of people with merged work in neul-labs, where clients and employers look for contributors.
- The organization-wide guide is [neul-labs/.github CONTRIBUTING.md](https://github.com/neul-labs/.github/blob/main/CONTRIBUTING.md); this file takes precedence where they differ.

## Reporting issues

When opening an issue, please include:

- The version (or commit) you're on
- Your platform / language runtime version
- A minimal reproduction
- What you expected vs. what happened

If you have a fix or workaround, mention it — even partial information helps.

## Pull requests

1. **Fork** the repository and create a feature branch from `main`.
2. **Make focused changes**: keep each PR scoped to one logical change.
3. **Add tests** for new behavior or bug fixes when there's a reasonable place to put them.
4. **Run existing tests** locally and ensure they pass.
5. **Write a clear commit message** that explains *why* the change is needed, not just *what* changed.
6. **Open a PR** with a description that covers motivation, approach, and any tradeoffs.

Smaller, well-described PRs are merged faster than large multi-purpose ones.

## Code style

- Match the existing style in the file you're editing.
- If the repo has a formatter or linter configured (`rustfmt`, `black`, `prettier`, etc.), run it before pushing.
- Add type annotations where the language supports them.
- Avoid drive-by reformatting unrelated code in the same PR.

## Tests

- Add tests for new behavior when there's a reasonable place to put them.
- Update tests that the change breaks rather than deleting them; if behavior is genuinely deprecated, document why in the PR.

## Benchmarks

The expression evaluator and the workflow engine have Go benchmarks:

```bash
go test -run '^$' -bench . ./internal/expressions/ ./internal/engine/
```

To compare a change with `main`, run them several times on each side and pass both files to [`benchstat`](https://pkg.go.dev/golang.org/x/perf/cmd/benchstat):

```bash
go install golang.org/x/perf/cmd/benchstat@latest

git switch main
go test -run '^$' -bench . -count 10 ./internal/expressions/ ./internal/engine/ > old.txt
git switch my-branch
go test -run '^$' -bench . -count 10 ./internal/expressions/ ./internal/engine/ > new.txt

benchstat old.txt new.txt
```

Both revisions need the same benchmark files. If your branch adds or changes a benchmark, copy its file over right after `git switch main`, so that both sides run the same code:

```bash
git checkout my-branch -- internal/engine/bench_test.go
```

## Documentation

- Update the README or docs site (`documentation/`) when public behavior changes.
- New features that are reachable from the public API need at least a one-paragraph note.

## Areas that need help

- Documentation polish and missing examples
- Test coverage on edge cases
- Platform-specific bug reports
- Real-world usage notes

## Code of conduct

- Be respectful and constructive.
- Focus on technical merit.
- Help others learn and improve.
- Don't tolerate harassment.

## Questions

Open an issue tagged `question` if you're unsure about:

- Whether a contribution is in scope
- How to set up the development environment
- Architecture or design decisions
- Whether a feature is planned

For anything else, open an issue or start a thread in [Discussions](https://github.com/neul-labs/m9m/discussions). Security reports go through [private vulnerability reporting](https://github.com/neul-labs/m9m/security/advisories/new) (see `SECURITY.md`).

## Releasing

1. Move the `[Unreleased]` entries in `CHANGELOG.md` into a new `## [X.Y.Z] - YYYY-MM-DD` section and update the compare links at the bottom.
2. Tag the release commit `vX.Y.Z` and push the tag (`git tag vX.Y.Z && git push origin vX.Y.Z`).
3. The release workflow builds the binaries, Docker image, npm and PyPI packages, and uses that `CHANGELOG.md` section as the GitHub Release notes. If the section is missing, the workflow stops before anything is published.

## Roadmap, labels and mentorship

- All open work for this project is on the Neul Labs roadmap board: https://github.com/orgs/neul-labs/projects/1
- `good first issue` marks small, self-contained tasks; `help wanted` marks work the maintainers would welcome; `agent-ready` marks issues that name the files involved and have "Done when" criteria, so a coding agent can pick them up.
- Comment on an issue to claim it before you start.
- `CLAUDE.md` in this repository lists the build, test and lint commands and the project layout.
- Ask questions in this repository's Discussions (Q&A category).
- If you'd like ongoing guidance while contributing, see the [Open Source Mentorship Programme](https://github.com/orgs/neul-labs/discussions/1).
- The organization-wide guide is at https://github.com/neul-labs/.github/blob/main/CONTRIBUTING.md and the code of conduct at https://github.com/neul-labs/.github/blob/main/CODE_OF_CONDUCT.md.
