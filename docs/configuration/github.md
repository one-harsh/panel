# GitHub

Panel reviews a pull request through `panel-github`, a separate program. It is early: only Panel's own repositories use it.

To set it up for several repositories at once, read [Managing Panel](managing.md) first.

- [Set it up](#set-it-up)
- [Run it in GitHub Actions](#run-it-in-github-actions)
- [What Panel posts](#what-panel-posts)
- [When Panel acts on its verdict](#when-panel-acts-on-its-verdict)
- [The App's permissions](#the-apps-permissions)

## Set it up

**1. Create a GitHub App** and install it on the repository. Give it at least *Pull requests: write* and *Contents: read*; [the others](#the-apps-permissions) are optional. For an organization's repositories, create it in the organization, so that it does not depend on one person's account.

If you administer a repository but do not own its organization, create the App under your own account and make it public, since a private one can be installed only on the account that owns it. You can then install it on that repository, unless the organization's owners have stopped repository administrators from installing Apps. If you leave, the owners should remove the App from the repository. Never use another project's App: its key works everywhere that App is installed.

**2. Add the adapter to the [settings](settings.md):**

```yaml
surfaces:
  github:
    command: [/opt/panel/bin/panel-github, --app-id, "12345", --key, "[file:/run/panel/app.pem]"]
    timeout: 2m
```

**The adapter deletes the key file once it has read it,** so give each run a fresh copy. To use a variable instead, write `"[env:NAME]"` and list it in the surface's [`environment`](settings.md#code-hosts).

**3. Review a pull request,** from a checkout that has its head, its merge base and its target branch:

```sh
panel review --settings panel.yaml --surface github \
  --repository acme/shop --change 42
```

## Run it in GitHub Actions

This workflow uses a model API key. Use [Codex with ChatGPT sign-in](settings.md#codex) for local reviews only.

[Panel's own workflow](../../.github/workflows/panel-review.yml) runs on every push to a pull request by the owner, a member or a collaborator, and on any pull request when one of them comments `/panel`. When one of them comments `/panel` and a question, such as `/panel why is this retried?`, Panel answers it there, and starts a review if they ask for one, if they argue against an open finding or risk, or if it finds a new problem. To use it in yours:

1. **Download a [release of Panel](https://github.com/one-harsh/panel/releases)** instead of building it. Put this step in place of the first job's Go setup and build steps, and `- *download` in place of `- *go` and `- *build` in the second job, with the checksum of the `linux_amd64` archive from the release's `checksums.txt`. A release can be changed, so the job runs only the archive you chose.

   ```yaml
   - &download
     name: Download Panel
     env:
       VERSION: <a release you have chosen, such as v0.1.0>
       SHA256: <the archive's checksum>
     run: |
       curl -fsSL -o "$RUNNER_TEMP/panel.tar.gz" "https://github.com/one-harsh/panel/releases/download/$VERSION/panel_${VERSION}_linux_amd64.tar.gz"
       echo "$SHA256  $RUNNER_TEMP/panel.tar.gz" | sha256sum -c
       mkdir -m 700 /home/runner/panel
       tar -xzf "$RUNNER_TEMP/panel.tar.gz" -C /home/runner/panel
   ```

2. **Add the settings** as `.github/panel.yaml`, with the adapter and key paths the workflow uses.
3. **Add two repository secrets:** `PANEL_APP_KEY`, the App's private key, and `REVIEW_API_KEY`, the model provider's key.
4. **Allow the events.** GitHub blocks `pull_request_target` in public repositories by default. Under **Settings → Actions → Policies**, add a policy for the workflow's file that allows `pull_request_target` and `issue_comment`.

**Both jobs hold both keys, so never build or run the pull request's code in them.** The workflow only fetches its commits, for Panel to read.

## What Panel posts

- **One review,** under the App's name, with each finding on its lines where GitHub allows. A finding keeps one thread across reviews, and Panel replies there once it is fixed or withdrawn.
- **A check named "Panel",** which holds Panel's record of the review. Anyone who can read the repository's checks can read it. GitHub deletes it with other checks, after 90 days by default.

## When Panel acts on its verdict

Panel only comments until you turn on [`acting`](settings.md#acting-on-the-verdict) for the repository. Requests for changes are the exception: a repository named in the settings gets them unless you turn those off.

| Verdict | The check, with `acting` on | The review |
|---|---|---|
| Approvable | Passes | Approves, with `acting` on |
| Blocked | Fails | Requests changes |
| Needs a person, or incomplete | Neutral, which GitHub accepts as passing | Comments |

With `acting` off, the check is always neutral, so do not make it a required one. With it on, if you make the check required, require an approval too, for the changes that need a person.

Panel withdraws its approval at the first review that finds the change blocked, incomplete or in need of a person, or that runs with `acting` off. It withdraws its request for changes at the first review that does not block.

**Turn on "Dismiss stale pull request approvals when new commits are pushed"** for the branch, wherever Panel approves. Otherwise an approval still counts after a push until the next review is out, even if that review fails or never starts.

### When it only comments

Panel neither approves nor requests changes:

- **where the target branch does not require a pull request before merging,** since GitHub would let the change merge regardless;
- **where its App cannot write contents,** since GitHub does not count its reviews;
- **where the branch's rules do not let the App dismiss reviews,** since Panel could not take its own back. If the rules name who may dismiss reviews, add the App;
- **on a pull request its own App opened.**

It also does not approve where the branch requires no approval. Its approval is never a code owner's, so where the branch requires their review, they still give it.

The adapter logs which of these keeps Panel from approving. A review says so when it cannot request changes because the App may not dismiss reviews, or when it leaves standing an approval its verdict does not support.

### When GitHub does not show the branch's rules

- **GitHub fails to answer:** the review stops with an error before it starts.
- **GitHub refuses to show the rulesets,** as for a private repository on a free plan: only branch protection counts, and the adapter logs it.
- **Branch protection is in use:** GitHub does not say whether it requires a pull request, so Panel requests changes either way.

## The App's permissions

| Permission | | Why |
|---|---|---|
| Pull requests: write | Required | Read the pull request and post the review |
| Contents: read | Required | Work out where the change starts |
| Issues: read | Optional | Read the issues the change says it resolves |
| Issues: write | Optional | React with 👀 to the comment that asked for a review. It also allows editing and closing issues; GitHub has no smaller permission for it |
| Checks and commit statuses: read | Optional | Read the results of other checks |
| Checks: write | Optional | Keep Panel's record of each review, so the next one starts from it, and fail the check of a blocked change where `acting` is on |
| Contents: write | Optional | Make Panel's approvals and requests for changes count, and resolve the thread of a finding that is fixed or withdrawn. Without it, Panel makes neither, and replies in the thread and collapses its comment instead |

**Leave *Contents: write* off unless you need it.** It lets anyone who steals the App's key push to unprotected branches.
