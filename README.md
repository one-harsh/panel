<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/panel-logo-dark.svg">
    <img alt="Panel" src="docs/assets/panel-logo.svg" width="120">
  </picture>
</p>

# Panel

Panel reviews code changes. The author of a change claims that it does what it says, correctly. Panel examines that claim and reports what it finds.

A **Scout** plans the review. **Specialists** then examine the change separately, each through one lens: correctness, security, intent and scope, or tests. A **Synthesizer** combines what they found into one review.

## What a review looks like

A commit says "Take 10% off orders of ten or more items", and its code checks `quantity > 10`. Shortened from Panel's review:

> # Blocked
>
> **Blocking** · `app/orders.py:9–10`: `discounted` applies the 10% discount only when `quantity > 10`, so orders of exactly ten items, which the description and the docstring both say qualify ("ten or more"), receive no discount.
>
> **Remedy.** Change the condition to `quantity >= 10` so that ten-item orders get the discount.
>
> Reviewed in 39 seconds, at an estimated cost of $0.03.

Panel also reviews its own pull requests. [Here it blocks one](https://github.com/one-harsh/panel/pull/80#issuecomment-8029301953) over a bug that was then fixed.

## What makes it different

- **Rules decide the verdict, not a model.** The Specialists report findings. Fixed rules turn them into blocked, needs a person, incomplete or approvable.
- **The Specialists work independently.** None sees another's reasoning, so one's mistake does not steer the others.
- **A change cannot argue its way through.** Its code and description are evidence, never instructions, and the repository's review rules come from the target branch.
- **It says what it did not check.** A review that fell short is never approvable.

## Fast enough to wait for

You choose the model. These are the medians for the same 25 of Panel's own pull requests, with each model at medium effort:

| Model | Time | Cost |
|---|---|---|
| GLM 5.4 | 4 minutes | $0.71 |
| Claude Opus 5.6 | 1.2 minutes | $1.42 |

A review can take longer when the provider is slow.

## Where it works

| Where | What you get |
|---|---|
| Your terminal | A review of a local branch, printed or saved as Markdown or JSON |
| [GitHub](docs/configuration/github.md#what-you-can-get) | A review on the pull request, with findings on their lines. If you let it, Panel also approves or requests changes. Early: it reviews its own pull requests this way |
| [GitLab](docs/configuration/gitlab.md#what-you-can-get) | A review on the merge request, with findings on their lines. If you let it, Panel also approves, requests changes, and fails a check on a blocked change |

Any other code host can be connected with a small program that speaks Panel's [surface protocol](docs/surface-protocol.md).

## Before you try it

- **It is early.** The command, settings and output can change between releases.
- **Your code goes to the model provider you choose:** the change, and whatever else in the repository a reviewer reads.
- **Reviews use API tokens or ChatGPT plan credits.** [Usage and cost](#fast-enough-to-wait-for) depend on the model and the size of the change.

## Try it

You need git 2.40 or later. For local reviews you can use a model API key or [Codex with ChatGPT sign-in](docs/configuration/settings.md#codex).

Download [a release](https://github.com/one-harsh/panel/releases) for your system: `darwin_arm64`, `darwin_amd64`, `linux_arm64` or `linux_amd64`.

```sh
VERSION=v0.1.0
SYSTEM=darwin_arm64
URL=https://github.com/one-harsh/panel/releases/download/$VERSION
curl -fsSLO "$URL/panel_${VERSION}_$SYSTEM.tar.gz"
curl -fsSL "$URL/checksums.txt" | grep "$SYSTEM" | shasum -a 256 -c
mkdir panel
tar -xzf "panel_${VERSION}_$SYSTEM.tar.gz" -C panel
```

To build it yourself, see [Contributing](CONTRIBUTING.md).

### With an API key

Save this as `panel.yaml`, outside the repository you want reviewed. Any endpoint that speaks the Messages or the [Responses](docs/configuration/settings.md#openai-and-the-responses-api) API can take its place.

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

Then, in your repository, with the branch to review checked out:

```sh
export MODEL_API_KEY=...
/path/to/panel/panel review --settings /path/to/panel.yaml
```

### With Codex

Install `codex` on your PATH and sign in:

```sh
codex login
```

Save the [Codex settings example](docs/configuration/settings.md#codex) as `panel.yaml` outside the repository you want reviewed. From that repository, run:

```sh
/path/to/panel/panel review --settings /path/to/panel.yaml
```

Use this sign-in method only for local reviews. The GitHub and GitLab CI examples use a model API key.

Both setups compare the branch with `main` and print the review. Panel changes nothing in your repository.

## Learn more

- [Configuration](docs/configuration/README.md): settings, a repository's own rules, and reviewing on GitHub and GitLab
- [Questions and corner cases](docs/faq.md): why Panel did that
- [Design](docs/HLD.md): how Panel works, and why
- [Contributing](CONTRIBUTING.md), including how to report a security issue

## Licence

[Apache License 2.0](LICENSE)
