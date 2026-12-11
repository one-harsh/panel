# Contributing to Panel

Panel is early. Its design is written in [`docs/HLD.md`](docs/HLD.md), and much of it is not built yet. Until a first release, the command, its settings and the format of a review's artifact can change without notice.

## Before a pull request

- **Open an issue first** for anything that changes behaviour, the design or a contract: the artifact, the settings, the command. A fix for a clear bug, with a test that fails without it, can go straight to a pull request.
- **Read [`CLAUDE.md`](CLAUDE.md).** It holds the rules every change to this repository follows: the invariants, what belongs in the design and what does not, comments, logging, and tests.

## Panel reviews pull requests to itself

A workflow reviews pull requests with the Panel on `main` and posts the review as a comment. It runs on its own when a pull request by the repository's owner, a member or a collaborator opens, is pushed to, is reopened or is marked ready, unless it is a draft. Any other pull request is reviewed when one of them comments `/panel` alone on a comment's first line, which also asks again after a push. Each review is a new comment, and the one before it is collapsed as outdated. Its findings are advice to weigh; a person decides what to change.

## What every change does

- **`task ci` passes:** tests, lint, an 85% coverage gate, and the build.
- **Mocks come from mockery,** never written by hand, and a unit test tests only its own package. Behaviour that spans packages is proven by an integration scenario.
- **A change to what reaches the model** (a charter, an opening, a tool, the provider seam) says in its description that the conformance lane ran, with its result and token usage. The conformance lane and the seeded set run against a real model and cost money, so a maintainer runs them.
- **Nothing a persona reads assumes one programming language.** Panel reviews code in any language.

## Sign off your commits

Every commit carries a `Signed-off-by` line (`git commit -s`), certifying the [Developer Certificate of Origin](https://developercertificate.org): that you wrote the change, or otherwise have the right to submit it under this project's licence.

## Reporting a security issue

Not in a public issue. Use this repository's private vulnerability reporting, under its Security tab.

## Licence

Panel is licensed under the [Apache License 2.0](LICENSE), and contributions to it are made under the same licence.
