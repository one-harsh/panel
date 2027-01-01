# Settings

A working example:

```yaml
providers:
  graphn:
    api: messages
    base_url: https://model.graphn.ai
    credential: "[env:MODEL_API_KEY]"
model:
  name: glm-5.4
  provider: graphn
  effort: medium
  prices: {fresh: 1.40, stored: 1.40, reused: 0.14, output: 4.40}
budget:
  token_cap: 800000
  time_limit: 25m
```

Panel stops with an error if a required setting is missing, or if it finds one it does not know.

- [The model](#the-model)
- [The budget](#the-budget)
- [Rules for every repository](#rules-for-every-repository)
- [Acting on the verdict](#acting-on-the-verdict)
- [Code hosts](#code-hosts)
- [Everything else](#everything-else)

## The model

| Setting | | What it is |
|---|---|---|
| `providers.<name>.api` | Required, unless `companion` is set | The protocol the endpoint speaks: `messages` or `responses` |
| `providers.<name>.companion` | In place of `api` | `codex` selects the Codex companion, which handles its own sign-in |
| `providers.<name>.credential` | Required, unless `companion` is set | [Where the API key is](#where-a-key-is): `"[env:NAME]"` or `"[file:/path]"`. The key itself never goes in the settings |
| `providers.<name>.base_url` | | The endpoint's address |
| `providers.<name>.cache_lifetime` | `5m`, or `30m` for `responses` | How long the endpoint keeps what Panel stored for reuse. It must be longer than a minute |
| `providers.<name>.max_output_tokens` | `128000` | The most the endpoint writes in one reply, reasoning included |
| `model.name` | Required | The model every reviewer uses |
| `model.provider` | Required | One of the names under `providers` |
| `model.effort` | The provider's own | How long the model reasons: `low`, `medium` or `high`, passed to the endpoint as given. Panel accepts no other effort |
| `model.prices` | | Prices per million tokens: `fresh`, `stored`, `reused` and `output`, in dollars unless `currency` says otherwise. Without them a review's cost is recorded as unknown |

### Where a key is

The model's key and the code host's are both named this way:

- **`"[env:NAME]"`** reads an environment variable. Use it when you run Panel by hand.
- **`"[file:/path]"`** reads a file, by absolute path, and **deletes it**, so give each run a fresh copy. It is the safer choice in CI, because no other program inherits the key. Panel does not run if it cannot delete the file, as on a read-only mount: copy the file first, or use a variable.

Quote the value, since YAML reads bare brackets as a list. Panel checks its settings and flags before it reads a key, so a mistake there leaves the model's file in place. One it can only find later, such as a revision that does not exist, does not. If a key is missing or empty, nothing is reviewed.

### Codex

For local reviews, keep `panel-codex` beside `panel`, as in a release. Install `codex` on your PATH and sign in to ChatGPT with `codex login`.

Do not use this sign-in method for hosted services or CI on public repositories. The companion requires ChatGPT sign-in. OpenAI recommends API keys for CI and warns against running Codex in public or untrusted environments. See [Codex authentication](https://developers.openai.com/codex/auth/).

```yaml
providers:
  codex:
    companion: codex
model:
  provider: codex
  name: gpt-6.2-sol
  effort: medium
  prices: {fresh: 2.00, stored: 2.50, reused: 0.10, output: 10.00}
budget:
  token_cap: 1000000
```

The optional prices estimate what the review would cost at [GPT-6.2 Sol standard API rates](https://developers.openai.com/api/docs/models/gpt-6.2-sol) in dollars per million tokens. ChatGPT sign-in uses plan credits. The estimate assumes requests of at most 272K input tokens and 30-minute cache writes.

Use only `companion: codex` in the provider entry. Panel records usage in the artifact.

To keep a transcript, add this to the settings:

```yaml
transcripts:
  directory: /path/to/transcripts
```

Panel records the exchange it sees, including instructions, assistant messages, tool calls and results. It requests reasoning summaries and records them when Codex provides them. An interrupted exchange can end without a final usage report.

### OpenAI and the Responses API

With `api: responses` and no `base_url`, Panel reaches OpenAI:

```yaml
providers:
  openai:
    api: responses
    credential: "[env:OPENAI_API_KEY]"
```

- **Price:** OpenAI charges 1.25 times the `fresh` price to store input for 30 minutes, so set `stored` to that. A `cache_lifetime` over 30 minutes asks for 12 hours, which costs more.
- **Privacy:** the endpoint keeps nothing of a review. Panel sends each reviewer's reasoning back itself.
- **Transcripts:** with `transcripts` on, Panel asks for summaries of the model's reasoning. OpenAI gives them only to a verified organization, and refuses every request from any other.

## The budget

| Setting | | What it is |
|---|---|---|
| `budget.token_cap` | Required | The most tokens one review may use |
| `budget.time_limit` | None | The longest one review may take, such as `25m`. Set it below any limit around it, such as a CI job's |
| `budget.question.token_cap` | `200000` | The most tokens answering one question may use, apart from any review |
| `budget.question.time_limit` | `5m` | How long Panel may look into one question before it has to answer |

A review that runs out is still published. It is marked incomplete, says what was not examined, and is never approvable. Reviewers stop a little early to report what they found, which can take a review slightly past the token cap.

## Rules for every repository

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

## Acting on the verdict

Every review states its verdict. Panel can also act on it: approve a change, request changes, or fail a check. [GitHub](github.md#when-panel-acts-on-its-verdict) and [GitLab](gitlab.md#block-a-merge) have all three, though GitLab counts the first two only on its paid plans.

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

## Code hosts

Panel publishes to a code host through an adapter, a separate program. The pages for [GitHub](github.md) and [GitLab](gitlab.md) show each one set up.

| Setting | | What it is |
|---|---|---|
| `surfaces.<name>.command` | Required | The adapter's program, by absolute path, and its arguments |
| `surfaces.<name>.timeout` | Required | How long each call to it may take, at most `10m` |
| `surfaces.<name>.acknowledge` | `true` | Mark the comment that asked for a review, once the review has started |
| `surfaces.<name>.environment` | | The environment variables it is given, by name. Each must be set |

An adapter gets only the variables listed here, and never the model's API key. Panel masks their values in what the adapter logs. The settings choose which program runs, so keep them where only the operator can write.

## Everything else

| Setting | What it does |
|---|---|
| `transcripts.directory` | Keep a transcript of each review here. It holds the code under review, and only its owner can read it |
| `trailer` | One line of Markdown, at most 200 characters, that ends every review |
