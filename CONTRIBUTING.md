# Contributing to Panel

Panel is early. Its design is written in [`docs/HLD.md`](docs/HLD.md), and much of it is not built yet. Until a first release, the command, its settings and the format of a review's artifact can change without notice.

## Before a pull request

- **Open an issue first** for anything that changes behaviour, the design or a contract: the artifact, the settings, the command. A fix for a clear bug, with a test that fails without it, can go straight to a pull request.
- **Read [`CLAUDE.md`](CLAUDE.md).** It holds the rules every change to this repository follows: the invariants, what belongs in the design and what does not, comments, logging, and tests.

## Setting up

You need Go 1.26, [Task](https://taskfile.dev) 3, and git 2.40 or later. Every routine action is a task, so that a local run and CI do the same thing:

| Command | What it does |
|---|---|
| `task` | Format, then run everything CI runs |
| `task ci` | The full pipeline: tests, lint, build |
| `task test` | Unit tests, then integration scenarios |
| `task test:cover` | Unit tests with coverage |
| `task lint` | `gofmt`, `go vet` and `golangci-lint` |
| `task generate:mocks` | Regenerate the mocks after changing an interface |
| `task protocol:generate` | Regenerate the protocol's Go code after changing `protocol/surface/v1/openrpc.json` |
| `task build` | Compile-check every module and build the programs into `bin/` |
| `task build:codex` | Build the optional [Codex companion](docs/configuration/settings.md#codex) beside `panel` |
| `task test:conformance` | Check that Panel works against a real model. Every run costs money |
| `task test:seeded` | Measure how good reviews are, on small changes with planted issues. `CASE=<name>` runs one case and `RUNS=<n>` repeats each. Every run costs money |

`task ci` fails when the mocks or the protocol's generated code are stale.

## Panel reviews pull requests to itself

A workflow reviews pull requests with the Panel on `main` and posts the review on the pull request. It runs on its own when a pull request by the repository's owner, a member or a collaborator opens, is pushed to, is reopened or is marked ready, unless it is a draft. Any other pull request is reviewed when one of them comments `/panel` alone on a comment's first line, which also asks again after a push. Each finding keeps one thread across reviews, and Panel replies there when its code moves, and once it is fixed or withdrawn. It approves a change with nothing that blocks it or needs a person, and requests changes on one that is blocked. If you think an open finding is wrong, say why on its thread. The next review, started by a push or `/panel`, weighs replies from the pull request's author and from anyone who can write to the repository.

## What every change does

- **`task ci` passes:** tests, lint, an 85% coverage gate, and the build.
- **Mocks come from mockery,** never written by hand, and a unit test tests only its own package. Behaviour that spans packages is proven by an integration scenario.
- **A change to what reaches the model** (a charter, an opening, a tool, the provider seam) says in its description that the conformance lane ran, with its result and token usage. The conformance lane and the seeded set run against a real model and cost money, so a maintainer runs them.
- **Nothing a persona reads assumes one programming language.** Panel reviews code in any language.

## Sign off your commits

Every commit carries a `Signed-off-by` line (`git commit -s`), certifying the [Developer Certificate of Origin](https://developercertificate.org): that you wrote the change, or otherwise have the right to submit it under this project's licence.

## Reporting a security issue

Not in a public issue. Use this repository's private vulnerability reporting, under its Security tab.

The [threat model](THREAT-MODEL.md) says what Panel protects against, and what it leaves to whoever runs it.

## Licence

Panel is licensed under the [Apache License 2.0](LICENSE), and contributions to it are made under the same licence.
