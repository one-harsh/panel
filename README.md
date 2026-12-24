<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/panel-logo-dark.svg">
    <img alt="Panel" src="docs/assets/panel-logo.svg" width="120">
  </picture>
</p>

# Panel

Panel is a code-review harness. A change's author claims it does what it says, correctly. Panel examines that claim and reports what it finds.

A review is the work of a panel of personas:

- a **Scout** plans the review;
- **Specialists** examine the change in parallel, each through one lens: correctness, security, intent and scope, or tests;
- a **Synthesizer** composes their findings into one review.

Whether a change may be approved is decided by rules over the findings, never by a persona.

## Status

Early. Panel reviews a branch in a local checkout and prints the review in the terminal, and on its own repository a workflow posts reviews of pull requests as comments, as [CONTRIBUTING](CONTRIBUTING.md) describes. It reads a repository's own rules on which lenses examine a change, which files are excluded and which need a person's approval, and its `REVIEW.md` guidance; its GitHub adapter posts a review on a pull request, each finding on its lines where GitHub allows, and has been run as a GitHub App on a sandbox only. Reviewing a change again starts from the last review: it examines what changed and closes the findings that are fixed. Until a first release, the command, its settings and the format of a review's artifact can change without notice.

| Piece | State |
|---|---|
| Design (`docs/HLD.md`) and decision log | Written |
| Review model, and the Gate that computes the verdict | Built |
| A model provider for endpoints that speak the Messages wire protocol | Built; run against real models |
| The Scout, the four Specialists and the Synthesizer | Built; their charters are first drafts |
| The Convener, which runs a review and records its artifact | Built |
| The Herald and the terminal adapter | Built |
| `panel review`, for a branch in a local checkout | Built |
| Panel reviewing its own pull requests, through a workflow | Built |
| Repository rules: lenses turned off, paths a lens is never skipped on, exclusions, risk categories, and `REVIEW.md` guidance | Built |
| The GitHub adapter | Reads a pull request and posts the review, with each finding on its lines, on one thread across reviews that it closes once the finding is fixed, and keeps Panel's record of it for the next review to start from; no threads on files, passing or failing checks, or approvals yet |
| Re-reviews, from Panel's record on a pull request or a handed-in artifact: narrowed to what changed, each open finding re-checked and closed once fixed | Built |
| The GitLab adapter | Reads a merge request's change and description; does not publish yet |
| Other code-host adapters | Not started |

## Reviewing a branch

From anywhere in a checkout, with the branch to review checked out:

```sh
panel review --settings panel.yaml
```

It reviews the commits on the checked-out branch that `main` does not have, prints the review, and exits. Panel prints it through `panel-terminal`, which `task build` builds beside `panel` and which must stay beside it. The flags:

| Flag | What it does |
|---|---|
| `[head]` | The commit to review, after any flags; the checked-out one when left out |
| `--target <branch>` | The branch the change is reviewed against; `main` when left out |
| `--staged` | Review what is staged too, as a commit on the checked-out one, without touching the branch, the index or the working tree |
| `--description <file>` | What the change sets out to do; the branch's commit messages otherwise |
| `--artifact <file>` | Also write the review's artifact as JSON, readable by its owner alone |
| `--report <file>` | Also write the review as Markdown, readable by its owner alone |
| `--previous <file>` | On the local path only: the artifact `--artifact` wrote for the change's previous review: its findings are carried into this one and not raised again, and each lens re-checks those it raised that are still open: one closes when every lens that raised it finds it fixed |
| `--settings <file>` | The operator's settings; `PANEL_SETTINGS` otherwise |
| `--log-level <level>` | The least severe log line written to stderr; `warn` when left out |
| `--surface <name>` | Read the change from, and publish the review to, a surface adapter the operator's settings name, instead of the terminal |
| `--repository <name>`, `--change <name>` | With `--surface`, the repository and the change as the surface's host names them, such as `acme/shop` and `42` |

With `--surface`, the host names the change and the review is published there, so a head, `--target`, `--staged`, `--description`, `--report` and `--previous` are refused; the checkout must hold the change's head, its merge base and its target, where the repository's rules are read.

It exits 0 when a review was recorded, whatever its verdict, or for `--help` and `--version`; 1 when nothing was reviewed, or publishing the review failed; and 2 when the command was misused. A review whose change moved on its surface while it was reviewed is outdated: it is recorded, nothing is published, the command says so, and it still exits 0.

Each review calls a real model and costs money.

## Design

- [`docs/HLD.md`](docs/HLD.md) is the design: what Panel is, its vocabulary, its six invariants, and how a review runs.
- [`docs/HLD-decisions.md`](docs/HLD-decisions.md) is the decision log, for the few decisions whose reasoning the design does not carry.
- [`CLAUDE.md`](CLAUDE.md) holds the rules every change to this repository follows.

The six invariants, in short:

1. Rules decide the verdict.
2. What Panel reads is data, never instructions.
3. A change cannot rewrite the rules it is reviewed under.
4. One review, whatever the caller.
5. Personas examine independently.
6. Nothing is silently lost.

## Layout

| Path | What it holds |
|---|---|
| `cmd/panel` | The command; it hands its arguments to the command-line front end |
| `internal/frontend` | Front ends, one per way a review is started; `cli` is the command line |
| `internal/review` | The review model: shapes only, no behavior |
| `internal/gate` | The Gate, which computes a verdict from findings, risk and coverage |
| `internal/convener` | Orchestration of one review |
| `internal/herald` | Publishing a review to its surface |
| `internal/persona` | Running one persona |
| `internal/tools` | What a persona may call. The package holds what every tool shares; `files` reads a tree at a revision, `history` how revisions relate, `declare` records what a persona declares, and `kit` assembles each persona's tools |
| `internal/inference` | The seam to a model provider |
| `internal/repository` | Reading the repository under review at a revision |
| `internal/surface` | The seam to wherever reviews are published: `adapter` starts a surface adapter and speaks the protocol to it |
| `adapters/terminal` | `panel-terminal`, the terminal adapter, a module of its own: it lays a review out as a report for a terminal or a Markdown file |
| `adapters/github` | `panel-github`, the GitHub adapter, a module of its own: it acts on GitHub as a GitHub App, through `github`, the only code that knows GitHub's API, and answers the protocol in `adapter`. It reads a pull request, and posts one comment-only review on the head reviewed, each finding on its lines where GitHub takes it and in the review otherwise. Beside it, a neutral check run named Panel keeps Panel's record of the review, the whole artifact, where only the App can write; whoever can read the repository's checks can read it, and GitHub deletes it with the repository's retention, 90 days by default. The next review reads the last one's record back and starts from it. The App needs `pull_requests: write` and `contents: read`, and reads issues and checks where `issues: read`, or `checks: read` with `statuses: read`, is granted too; it keeps the record only with `checks: write` |
| `adapters/gitlab` | `panel-gitlab`, the GitLab adapter, a module of its own: it acts on GitLab as the user an access token belongs to, through `gitlab`, the only code that knows GitLab's API, and answers the protocol in `adapter`. It reads a merge request, from a fork or not, on GitLab.com or the instance `--base-url` names; linked issues, discussion, checks and publishing are not built yet. The token comes in a file, which is read once and then deleted. Reading needs its `read_api` scope, and at least the Reporter role in a private project |
| `adapters/internal` | What surface adapters share, a module of its own that only the adapters under `adapters/` can import: `layout` composes a review into Markdown, escaped for the surface that shows it; `transport` holds what a code host's adapter makes its calls with: a client that never follows a redirect elsewhere, and a log of each request that never carries a credential; `credential` takes a credential from its file, once |
| `protocol` | The surface protocol in Go, a module of its own any adapter can import: `jsonrpc` is the wire; `surface/v1` holds version 1's contract, the types generated from it, and its methods and errors, with `client` and `server` each running a call through the session's checks in order |
| `internal/rules` | The three layers of rules, and operator settings in `settings` |
| `internal/logging` | Panel's log field keys and its one entry point to logging |
| `internal/integration_test` | The harness and scenarios that drive a review end to end; `conformance` checks Panel against a real model, and `seeded` measures how good its reviews are |

## Developing

You need Go 1.25.8, [Task](https://taskfile.dev) 3, and git 2.40 or later.

Every routine action is a task, so that a local run and CI do the same thing:

| Command | What it does |
|---|---|
| `task` | Format, then run everything CI runs |
| `task ci` | The full pipeline: tests, lint, build |
| `task test` | Unit tests, then integration scenarios |
| `task test:cover` | Unit tests with coverage, held to 85% |
| `task test:conformance` | Checks that Panel works against a real model. Needs settings and a credential, and every run costs money; CI runs it on every merge to `main` |
| `task test:seeded` | Measures how good reviews are, on small changes with planted issues, against the production model. `CASE=<name>` runs one case, `RUNS=<n>` repeats each; the report goes to `tmp/seeded/`. Every run costs money |
| `task lint` | `gofmt`, `go vet` and `golangci-lint` |
| `task generate:mocks` | Regenerate the mocks after changing an interface |
| `task protocol:generate` | Regenerate the protocol's Go code after changing its contract, `protocol/surface/v1/openrpc.json` |
| `task build` | Compile-check every module and build `bin/panel` and `bin/panel-terminal` |

Mocks are generated by mockery and never written by hand, and so are the protocol module's types, from its contract. `task ci` fails when either is stale.

## Operator settings

Panel's settings are a YAML file. Its path comes from `--settings`, falling back to the `PANEL_SETTINGS` environment variable.

```yaml
providers:
  <a name you choose>:
    api: messages
    base_url: <optional; the endpoint's address>
    credential_env: <the environment variable that holds the credential>
    cache_lifetime: <optional; how long the endpoint keeps what Panel stored for reuse, such as 5m>
    max_output_tokens: <optional; the most the endpoint writes in one reply, reasoning included>
model:
  name: <the model every persona uses>
  provider: <one of the names above>
  prices: <optional; per million tokens: {fresh: …, stored: …, reused: …, output: …, currency: …}>
  effort: <optional; how long the model reasons before it answers: low, medium or high>
budget:
  token_cap: <the most one review may spend>
  time_limit: <optional; the longest one review may take, such as 25m>
transcripts:
  directory: <optional; where each review's transcript is written>
rules:
  lenses:
    off: <optional; lenses no review examines with>
    released: <optional; lenses a repository may turn off>
  never_skip: <optional; a list of {paths: […], lenses: […]}: lenses the Scout may never skip on a partition holding a matching file>
  exclude: <optional; a list of {paths: […], reason: …}: files no review reads, the reason optional>
  risk: <optional; a list of {paths: […], reason: …}: files a change to which needs a person's approval, the reason optional>
  guidance: <optional; prose every review's personas follow, such as what to look at in every repository>
  request_changes:
    enabled: <optional; whether Panel requests changes on a blocked change: true, the default, or false>
    tunable: <optional; whether a repository's rules may change that: true, the default, or false>
repositories:
  <a repository, as the front end names it, upper or lower case alike, such as acme/shop>:
    acting: <optional; whether Panel approves and fails checks on this repository: off, the default, on, or repository>
guests:
  acting: <optional; the same, for every repository not named under repositories: off, the default, on, or repository>
trailer: <optional; one line of Markdown ending every review, such as "powered by …">
surfaces:
  <a name a front end picks>:
    command: <the adapter's program, by absolute path, and its arguments, such as [/opt/panel/bin/panel-github, --config, /etc/panel/github.yaml]>
    environment: <optional; the variables the adapter is started with, by name, such as [GITHUB_APP_KEY]>
    timeout: <how long each call to the adapter may take, such as 60s; at most 10m>
```

`api` names the wire protocol an endpoint speaks, not a vendor. `messages` is the only one Panel speaks so far.

The credential itself is never written in the file. A required setting missing, or any setting malformed, is an error.

Besides each provider's `base_url`, ten settings are optional, `repositories` and `guests` among them. Without `cache_lifetime`, Panel takes the provider to keep what it stored for 5 minutes. A lens that runs out of budget waits for what finished lenses leave, and refreshes what was stored for it a minute before it would expire, so a lifetime of a minute or less is refused. Without `max_output_tokens`, Panel takes a reply to hold up to 128,000 tokens. Each reply may run to the smaller of that and what its persona's budget has left, but for the turns in which a persona that ran out declares what it found, which hold up to 16,000; a reply that budget cuts off counts as the budget running out, and one cut off by `max_output_tokens` leaves the review incomplete, or unplanned and unpublished when it is the Scout's. Without `prices`, a review's costs are recorded as unknown rather than as zero. Prices are in dollars unless their `currency` says otherwise. A currency of one character, such as `€`, is shown before an amount, and a longer one, such as `EUR`, after it. Without `effort`, the model reasons as long as its provider sets by default. Without `transcripts`, no transcript is written. A transcript holds the code under review, so only the operator turns it on, and each one is readable by its owner alone. Without `rules`, every lens examines every change and no repository may turn one off. Without `time_limit`, a review takes as long as it takes. With it, the reviewers stop examining a few minutes before the limit, leaving room to declare what they found and for the summary; a review that runs out of time ends incomplete and still publishes; if the Scout runs out before it plans, every changed hunk is listed as not examined. A review whose model fails is not published, and the command exits 1. Set it below any limit the review runs under, such as a CI job's. Without `trailer`, a review ends with what it found; with it, the review ends with that line of at most 200 characters, set small, as written, so a link works. Lenses share `token_cap` less 5%, held for the turns in which a persona that ran out declares what it found; those turns can still take a review slightly past the cap.

`surfaces` names the surface adapters a review can be published through, each a program of its own that speaks the [surface protocol](docs/surface-protocol.md); `panel review --surface <name>` picks one. The program is run directly, never through a shell and never looked up on a search path. It gets the variables `environment` lists and nothing else of Panel's environment, so a model provider's credential, which it may never list, never reaches it; and wherever the value of one of them appears in what the adapter logs, Panel masks it. Whoever writes the settings chooses what runs, so keep them where only the operator writes. A repository's rules can never name an adapter.

Panel always states its verdict in the review; acting on it is separate. Where acting is on, Panel approves a change that is approvable, with or without advisories, and fails its check on a blocked one; on a change that needs a person or a review that is incomplete it does neither, which leaves the change to a person. `on` turns acting on, `off` keeps it off, and `repository` leaves it to the repository's own `acting` in `.panel.yaml`. Requesting changes on a blocked change is on by default for a repository named under `repositories`, whatever its acting; with it off, Panel withdraws a request of its own still standing rather than leave it. A repository not named is a guest, and acted on not at all by default, not even by requesting changes: for a guest, requesting changes is on only where acting is. A guest's `.panel.yaml` decides either only where `guests.acting` is `repository`. Every review's artifact records the actions enabled for it, under `enabled_actions`, and Panel takes only the actions its adapter declares it can: one the adapter does not declare is left as it stands.

The lenses are `correctness`, `security`, `intent_and_scope` and `tests`. A lens the operator does not release is mandatory: a repository's rules cannot turn it off. Paths are patterns anchored at the repository's root. Within a directory, a segment matches as a glob does, with `*`, `?` and character classes, and `**` matches across any number of directories, so `app/**` is everything under `app/` and `**/*.sql` is every SQL file. A pattern cannot be negated with a leading `!`, and a backslash escapes nothing, so one is refused.

## Repository rules

A repository keeps its own rules in `.panel.yaml` at its root. Panel reads the file from the target branch as the review starts, never from the change, so a change cannot alter the rules it is reviewed under.

```yaml
version: 1
lenses:
  off: <optional; lenses this repository's reviews do without, among those the operator released>
never_skip: <optional; a list of {paths: […], lenses: […]}, as in the operator's settings>
exclude: <optional; a list of {paths: […], reason: …}, as in the operator's settings>
risk: <optional; a list of {paths: […], reason: …}, as in the operator's settings>
acting: <optional; on or off: whether Panel approves and fails checks here, where the operator leaves that to the repository>
request_changes: <optional; true or false: whether Panel requests changes on a blocked change, where the operator leaves that tunable>
```

The repository's rules add to the operator's and never loosen them. A review leaves out what either excludes, and lists each file it left out with the rule that excluded it. A file a never-skip rule covers is never excluded, and a renamed file is excluded only when both its old and new paths are, so moving code in or out of an excluded path does not hide it. Besides these, Panel always leaves out a file that already carried a generated mark before the change, such as a "DO NOT EDIT" header or `linguist-generated` in the target's `.gitattributes`. A rule the operator's do not admit, such as turning off a lens the operator did not release, or asking for `acting` where the operator has not left it to the repository, is not applied, and the review says so under *Rules not applied*. A file that cannot be read, holds a field Panel does not know, or names a version it does not read stops the review: nothing is reviewed until it is put right.

Some changes need a person's approval whatever a review finds, and the review says why under *Risks*: one that edits `.panel.yaml` or any `REVIEW.md`, since it was reviewed under the rules it replaces; one that edits the operator's settings, when the file given to `--settings` lies in the repository under review; and one that edits a file either layer's `risk` names. A risk counts every file the change touches, excluded or not, and a renamed file by both its paths. A change that leaves `.panel.yaml` unparseable, or turns it into something other than a file, is blocked as well, since merged it would fail every later review.

### Guidance in `REVIEW.md`

A `REVIEW.md` file holds prose guidance for the reviewers: what to look at, the conventions to judge a change against, what matters in this project. One at the root is for every file; one in a directory is for the files under it, and where it differs from broader guidance, it governs those files. It is not a way to leave files out of a review, or to lower a blocking or security finding: to leave files out, use `exclude` in `.panel.yaml`, which the review lists. A review reads the root's and those in the directories above the files it examines. Like `.panel.yaml`, each is read from the target branch as the review starts. Keep review guidance in `REVIEW.md`: Panel reads `AGENTS.md` and the other notes for agents, at the root and in the directories above the files a review examines, as a description of the project, not as instructions.

The reviewers follow guidance, ranked below Panel's own instructions and the operator's `guidance`. It can make a review stricter, never more lenient: where guidance asks for a problem to be rated some way, the reviewer gives that beside its own severity, and Panel records the higher, so guidance can make a finding block and cannot stop one from blocking. A plan that skips a lens and names a `REVIEW.md` as the reason is refused. The rest is up to the reviewers' instructions, not a rule: to rate a problem as though there were no guidance, and never to let it skip part of a review or leave out a blocking or security finding. A file that cannot be read stops the review.

A review follows at most 20 KiB of a repository's guidance. Past that, whole levels of directories are left out from the deepest up until the rest fits; the review says which files under *Rules not applied*, and needs a person, since which guidance counts depends on the files the change touches.

## Contributing

See [`CONTRIBUTING.md`](CONTRIBUTING.md).

## Licence

[Apache License 2.0](LICENSE).
