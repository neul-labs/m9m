# Contributing

Thanks for your interest in contributing. This project is part of an active development portfolio; APIs and behavior may change between releases. Issues and PRs are welcome.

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
