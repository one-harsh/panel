# Configuration

Two files configure Panel:

| File | Whose it is | What it decides |
|---|---|---|
| The settings, such as `panel.yaml` | The operator: whoever runs Panel | The model, the budget, where reviews are published, and rules for every repository |
| `.panel.yaml`, at a repository's root | The repository | Its own rules, which add to the operator's and never loosen them |

A repository can also guide its reviewers in prose, in [`REVIEW.md`](#guidance-in-reviewmd).

- [The command](#the-command)
- [Settings](#settings)
- [A repository's rules](#a-repositorys-rules)
- [Guidance in `REVIEW.md`](#guidance-in-reviewmd)
- [Reviewing on GitHub](#reviewing-on-github)

## The command

```sh
panel review --settings panel.yaml
```

This reviews the commits on the checked-out branch that `main` does not have, and prints the review. `panel-terminal` does the printing and must stay beside `panel`, where `task build` puts it.

| Flag | What it does |
|---|---|
| `[head]` | The commit to review, given after any flags. The checked-out one by default |
| `--target <branch>` | The branch the change is reviewed against. `main` by default |
| `--staged` | Also review what is staged. The branch, the index and the working tree are not touched |
| `--description <file>` | What the change sets out to do. The commit messages by default |
| `--report <file>` | Also write the review as Markdown |
| `--artifact <file>` | Also write the review as JSON |
| `--previous <file>` | Start from an earlier review of the same change, as `--artifact` wrote it. Its open findings are checked again, not raised twice. If the change has not moved since that review, its code is not examined again |
| `--settings <file>` | The settings. The `PANEL_SETTINGS` environment variable by default |
| `--log-level <level>` | The least severe log line to show. `warn` by default |
| `--surface <name>` | Review a change on a code host, as set up below for [GitHub](#reviewing-on-github) or [GitLab](#reviewing-on-gitlab) |
| `--repository <name>`, `--change <name>` | With `--surface`, which change, such as `acme/shop` and `42` |
| `--request <name>` | With `--surface`, the comment that asked for the review, such as `4051`, to mark as seen |

Only their owner can read the files `--report` and `--artifact` write.

| Exit code | Meaning |
|---|---|
| 0 | A review was recorded, whatever its verdict. This includes a review not published because the change moved while it ran |
| 1 | Nothing was reviewed, or publishing failed |
| 2 | The command was misused |

## Settings

A working example:

```yaml
providers:
  graphn:
    api: messages
    base_url: https://model.graphn.ai
    credential_env: MODEL_API_KEY
model:
  name: glm-5.3
  provider: graphn
  effort: medium
  prices: {fresh: 1.40, stored: 1.40, reused: 0.14, output: 4.40}
budget:
  token_cap: 800000
  time_limit: 25m
```

Panel stops with an error if a required setting is missing, or if it finds one it does not know.

### The model

| Setting | | What it is |
|---|---|---|
| `providers.<name>.api` | Required | The protocol the endpoint speaks: `messages` or `responses` |
| `providers.<name>.credential_env` | Required | The environment variable that holds the API key. The key itself never goes in the file |
| `providers.<name>.base_url` | | The endpoint's address |
| `providers.<name>.cache_lifetime` | `5m`, or `30m` for `responses` | How long the endpoint keeps what Panel stored for reuse. It must be longer than a minute |
| `providers.<name>.max_output_tokens` | `128000` | The most the endpoint writes in one reply, reasoning included |
| `model.name` | Required | The model every reviewer uses |
| `model.provider` | Required | One of the names under `providers` |
| `model.effort` | The provider's own | How long the model reasons: `low`, `medium` or `high`, passed to the endpoint as given. Panel accepts no other effort |
| `model.prices` | | Prices per million tokens: `fresh`, `stored`, `reused` and `output`, in dollars unless `currency` says otherwise. Without them a review's cost is recorded as unknown |

With `api: responses`, Panel speaks the Responses API, and without `base_url` it reaches OpenAI's:

```yaml
providers:
  openai:
    api: responses
    credential_env: OPENAI_API_KEY
```

- The endpoint keeps nothing of a review: Panel sends each reviewer's reasoning back itself.
- What Panel stores for reuse is kept 30 minutes. A `cache_lifetime` longer than that asks for 12 hours, which costs more to store.
- OpenAI charges 1.25 times the `fresh` price to store input for 30 minutes, so set `stored` to that.
- With `transcripts` on, Panel asks for summaries of the model's reasoning to record them. OpenAI gives them only to a verified organization, and refuses every request from any other.

### The budget

| Setting | | What it is |
|---|---|---|
| `budget.token_cap` | Required | The most tokens one review may use |
| `budget.time_limit` | None | The longest one review may take, such as `25m`. Set it below any limit around it, such as a CI job's |

A review that runs out of tokens or time is still published. It is marked incomplete, says what was not examined, and is never approvable. Reviewers stop a little early to leave room to report what they found, which can take a review slightly past the token cap.

### Rules for every repository

```yaml
rules:
  lenses:
    off: [tests]
    released: [intent_and_scope]
  never_skip:
    - {paths: ["auth/**"], lenses: [security]}
  exclude:
    - {paths: ["vendor/**"], reason: third-party code}
  risk:
    - {paths: ["**/*.sql"], reason: changes the database}
  guidance: Treat a change to a public API as breaking unless its description says otherwise.
```

| Setting | What it does |
|---|---|
| `rules.lenses.off` | Lenses no review uses. The lenses are `correctness`, `security`, `intent_and_scope` and `tests` |
| `rules.lenses.released` | Lenses a repository may turn off for itself. It cannot turn off any other |
| `rules.never_skip` | Lenses that must always examine matching files |
| `rules.exclude` | Files no review reads. The review lists each one it left out |
| `rules.risk` | Files a change to which always needs a person's approval |
| `rules.guidance` | Prose every reviewer follows |

**Paths** start at the repository's root. `*` and `?` match within a directory, and `**` matches across directories: `app/**` is everything under `app/`, and `**/*.sql` is every SQL file. A pattern that starts with `!` or contains `\` is refused.

### Acting on the verdict

Every review states its verdict. Panel can also act on it, by approving a change, failing a check or requesting changes.

```yaml
repositories:
  acme/shop:
    acting: on
guests:
  acting: off
```

| Setting | | What it does |
|---|---|---|
| `repositories.<name>.acting` | `off` | Whether Panel approves an approvable change and fails its check on a blocked one. `repository` leaves the choice to the repository's own rules |
| `guests.acting` | `off` | The same, for every repository not named above |
| `rules.request_changes.enabled` | `true` | Whether Panel requests changes on a blocked change. For a repository not named above, this also needs `acting` |
| `rules.request_changes.tunable` | `true` | Whether a repository may change that for itself |

A change that needs a person, or whose review is incomplete, is neither approved nor failed.

On GitHub, with `acting` on, Panel's check named "Panel" fails on a blocked change and passes on an approvable one. On any other verdict, and always with `acting` off, the check is neutral, which GitHub accepts as passing. So where you make it a required check, require an approval too, for the changes that need a person.

With `acting` on, Panel also approves an approvable change. It withdraws its approval at the first review that finds the change blocked, incomplete or in need of a person, or that runs with `acting` off. It requests changes on a blocked one, and withdraws its request at the first review that does not block. Both have limits:

- **Only where the target branch requires a pull request before merging,** by a ruleset or by branch protection. Anywhere else, GitHub lets the change merge regardless, so Panel only comments. GitHub does not tell Panel whether branch protection requires one, so there Panel requests changes either way.
- **Approving, only where the branch requires at least one approval.** Panel's counts as one of them. It is never a code owner's, so where the branch requires their review, they still give it.
- **Only where its App can write contents.** GitHub does not count reviews from anyone who cannot push.
- **Never on a pull request its own App opened.**
- **Never where the branch's rules do not let the App dismiss reviews,** since Panel could not take its approval or request back. A blocked review says so, and so does any review that leaves standing an approval its verdict does not support. If the rules name who may dismiss reviews, add the App.

The adapter logs which of these keeps Panel from approving.

**An approval outlives the code it was given for, until the next review is out.** After a push, the earlier approval still counts while Panel reviews, and it goes on counting if that review fails, is cancelled or never starts, as when a workflow does not review an outside contributor's push. So where Panel approves, turn on **Dismiss stale pull request approvals when new commits are pushed** for the branch.

If GitHub fails to answer which rules the target branch has, the review stops with an error before it starts. If it refuses to show the rulesets, as for a private repository on a free plan, only branch protection counts, and the adapter logs it.

### Everything else

| Setting | What it does |
|---|---|
| `transcripts.directory` | Keep a transcript of each review here. It holds the code under review, and only its owner can read it |
| `trailer` | One line of Markdown, at most 200 characters, that ends every review |
| `surfaces` | The code hosts Panel can publish to, [described below](#reviewing-on-github) |

## A repository's rules

A repository keeps its own rules in `.panel.yaml` at its root:

```yaml
version: 1
lenses:
  off: [intent_and_scope]
never_skip:
  - {paths: ["billing/**"], lenses: [correctness, tests]}
exclude:
  - {paths: ["docs/archive/**"], reason: kept for reference}
risk:
  - {paths: ["deploy/**"], reason: changes production}
```

`never_skip`, `exclude` and `risk` work as they do in the settings. `acting: on` or `off`, and `request_changes: true` or `false`, apply only where the operator leaves them to the repository.

- **A change cannot loosen the rules it is reviewed under.** Panel reads them from the target branch, never from the change.
- **A rule the operator does not allow is not applied,** and the review says so.
- **A file Panel cannot read, or that holds a field it does not know, stops the review.**

**Exclusions have limits.** A file that a `never_skip` rule covers is never excluded. A renamed file is excluded only if both its old and new paths are. Panel also leaves out files that were already marked as generated before the change, with a "DO NOT EDIT" header or `linguist-generated` in `.gitattributes`.

**Some changes always need a person,** whatever the review finds:

- a change to `.panel.yaml` or any `REVIEW.md`;
- a change to the operator's settings, if that file is in the repository;
- a change to a file that a `risk` rule names, even if the file is excluded.

A change that would leave `.panel.yaml` unreadable is also blocked, because every later review would fail.

## Guidance in `REVIEW.md`

`REVIEW.md` tells reviewers in prose what matters in this project: what to look at, and which conventions to hold a change to. One at the root covers every file. One in a directory covers the files under it, and wins there where the two differ.

- **It can make a review stricter, never more lenient.** It can raise a finding to blocking, but cannot lower one or leave part of a change unexamined. To leave files out, use `exclude`.
- **It is read from the target branch,** like `.panel.yaml`.
- **A review follows at most 20 KiB of it.** Past that, the deepest directories' guidance is left out first. The review names the files it left out, and needs a person.

Panel also reads files such as `AGENTS.md`, but only as a description of the project, not as instructions.

## Reviewing on GitHub

Panel publishes to a code host through an adapter, a separate program. `panel-github`, the one for GitHub, is early: only Panel's own repositories use it.

**1. Create a GitHub App** and install it on the repository. For an organization's repositories, create it in the organization, so that it does not depend on one person's account. Reviews appear under the App's name. Give it these permissions:

| Permission | | Why |
|---|---|---|
| Pull requests: write | Required | Read the pull request and post the review |
| Contents: read | Required | Work out where the change starts |
| Issues: read | Optional | Read the issues the change says it resolves |
| Issues: write | Optional | React with 👀 to the comment that asked for a review. GitHub has no smaller permission for it, and this one also allows editing and closing issues |
| Checks and commit statuses: read | Optional | Read the results of other checks |
| Checks: write | Optional | Keep Panel's record of each review, so the next one starts from it, and fail the check of a blocked change where `acting` is on |
| Contents: write | Optional | Resolve the thread of a finding that is fixed or withdrawn. Without it, Panel replies and collapses its comment. It is also what makes an approval or a request for changes count towards merging; without it, Panel makes neither. It also lets anyone who steals the App's key push to unprotected branches, so leave it off unless you need it |

**2. Add the adapter to the settings:**

```yaml
surfaces:
  github:
    command: [/opt/panel/bin/panel-github, --app-id, "12345", --key-file, /run/panel/app.pem]
    timeout: 2m
```

**The adapter deletes the key file once it has read it,** so give each run a fresh copy.

**3. Review a pull request,** from a checkout that has its head, its merge base and its target branch:

```sh
panel review --settings panel.yaml --surface github \
  --repository acme/shop --change 42
```

Panel posts one review, with each finding on its lines where GitHub allows. A finding keeps one thread across reviews, and Panel replies there once it is fixed or withdrawn.

**Panel's record** of a review is in the check named "Panel". Anyone who can read the repository's checks can read it, and GitHub deletes it with other checks, after 90 days by default. With `acting` off, do not make it a required check: it is then neutral whatever the verdict.

### In GitHub Actions

[Panel's own workflow](../.github/workflows/panel-review.yml) runs on every push to a pull request by the owner, a member or a collaborator, and on any pull request when one of them comments `/panel`. To use it in another repository:

1. **Get Panel from its repository.** Panel's workflow builds the code it is in. Yours needs a second checkout. Use its path in the Go setup too, and run the build commands in that folder:

   ```yaml
   - uses: actions/checkout@v7
     with:
       repository: one-harsh/panel
       ref: <a commit you have chosen>
       path: .panel-source
       persist-credentials: false
   ```

2. **Add the settings** as `.github/panel.yaml`, with the adapter and key paths the workflow uses.
3. **Add two repository secrets:** `PANEL_APP_KEY`, the App's private key, and `REVIEW_API_KEY`, the model provider's key.
4. **Allow the events,** if the repository is public. GitHub blocks `pull_request_target` there by default. Under **Settings → Actions → Policies**, add a policy for the workflow's file that allows `pull_request_target` and `issue_comment`.

**The job holds both keys, so never build or run the pull request's code in it.** The workflow only fetches its commits, for Panel to read. That fetch uses no login, so it works only for a public repository.

## Reviewing on GitLab

`panel-gitlab` is still being built. It sums the review up in one comment, and opens a thread for each finding on its lines, or on its file where the diff shows no lines. A finding about a whole file keeps its thread on the file, even when the diff shows its lines. A thread that is not on exactly what its finding is about says so first: lines the diff does not show get theirs on the nearest line it does, and a blocking finding about no changed file gets one on another line. An advisory one, and any finding whose thread GitLab does not take, is set out in the summary instead. A finding keeps one thread across reviews, and Panel replies there once it is fixed or withdrawn, and resolves it. A project that merges only once every thread is resolved waits for these too, advisory ones included.

**1. Create an access token** with the `api` scope, for an account that only Panel uses, such as a [service account](https://docs.gitlab.com/user/profile/service_accounts/). Reviews appear under that account's name. Give it the Reporter role on the project. Panel stages its threads as draft comments, and GitLab publishes all of an account's drafts together, so Panel does not publish a review with new threads or replies while the account has a draft that someone else wrote.

**2. Add the adapter to the settings.** `--base-url` is needed only if the instance is not GitLab.com:

```yaml
surfaces:
  gitlab:
    command: [/opt/panel/bin/panel-gitlab, --token-file, /run/panel/token, --base-url, "https://gitlab.example.com"]
    timeout: 2m
```

**The adapter deletes the token file once it has read it,** so give each run a fresh copy.

**3. Review a merge request,** from a checkout that has its head, its merge base and its target branch:

```sh
panel review --settings panel.yaml --surface gitlab \
  --repository group/project --change 42
```

**Panel's record** of a review is hidden in its summary comment. Anyone who can read the merge request can read it, and emails about the comment can show it as text. Panel removes it once a later review is out. If anyone else edits that comment first, the next review covers the whole change.

Panel leaves out issues and internal comments that some readers of the merge request cannot see. `--include-confidential` takes them in.

### In GitLab CI

[An example job](../adapters/gitlab/panel-review.gitlab-ci.yml) reviews a merge request when it is opened, reopened or marked ready, when commits are pushed to it, and when someone requests a review from Panel's account, which is also how a draft gets one. Only a person with at least the Developer role starts a review. The project's webhook starts the job through a pipeline trigger, on the default branch, so a merge request cannot change the job that holds the keys. To set it up:

1. **Add the job** to `.gitlab-ci.yml` on the default branch, with the commit of Panel it builds.
2. **Add the settings** as `.gitlab/panel.yaml`, with the adapter's command as the job runs it, `[/panel/panel-gitlab, --token-file, /panel/token]`, and a `timeout` for its calls, such as `2m`. If the instance is not GitLab.com, the command also needs `--base-url`, as above.
3. **Add two CI/CD variables,** both protected and masked: `PANEL_GITLAB_TOKEN`, of type File, holding the access token, and `REVIEW_API_KEY`, the model provider's key. Protected keeps them from pipelines on unprotected branches, where a merge request's own `.gitlab-ci.yml` runs, so keep the default branch protected.
4. **Create a pipeline trigger token,** as a member who may run pipelines on the default branch. The job runs as that member. Keep the token as secret as a key, since holding it lets one start reviews.
5. **Add a webhook** for merge request events alone, to `https://<your GitLab instance>/api/v4/projects/<project id>/ref/<default branch>/trigger/pipeline?token=<trigger token>`, with the token masked in its URL. Comment events are not needed, and each would start a pipeline.

Every merge request event starts a pipeline. One that asks for no review ends once the adapter is built, and its log says why.

**The job holds both keys, so never build or run the merge request's code in it.**

## Other adapters

| Setting | | What it is |
|---|---|---|
| `surfaces.<name>.command` | Required | The adapter's program, by absolute path, and its arguments |
| `surfaces.<name>.timeout` | Required | How long each call to it may take, at most `10m` |
| `surfaces.<name>.acknowledge` | `true` | Mark the comment that asked for a review, once the review has started |
| `surfaces.<name>.environment` | | The environment variables it is given, by name |

An adapter gets only the variables listed here, and never the model's API key. Panel masks their values in what the adapter logs. The settings choose which program runs, so keep them where only the operator can write.

To connect another code host, see the [surface protocol](surface-protocol.md).
