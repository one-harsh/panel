# GitHub

Panel reviews a pull request through `panel-github`, a separate program. It is early: only Panel's own repositories use it.

To set it up for several repositories at once, read [Managing Panel](managing.md) first.

- [What you can get](#what-you-can-get)
- [Set it up](#set-it-up)
- [Run it in GitHub Actions](#run-it-in-github-actions)
- [When Panel acts on its verdict](#when-panel-acts-on-its-verdict)

If Panel does something you did not expect, see [Questions and corner cases](../faq.md).

## What you can get

Panel runs as a GitHub App that you create. The App always needs *Pull requests: write* and *Contents: read*. Give it more only for what you want:

| You get | The App also needs | You also turn on |
|---|---|---|
| [Reviews started by a push, or by a `/panel` comment](#start-a-review) | | [The workflow](#run-it-in-github-actions) |
| [A review, with findings on their lines](#a-review-with-findings-on-their-lines) | | |
| The issues a pull request closes, read as part of the review | *Issues: read* | |
| [👀 on the `/panel` comment, once the review starts](#start-a-review) | *Issues: write* | |
| [Answers to your questions about the pull request](#ask-a-question) | | The workflow |
| [Answers to your replies, and reviews that follow up on the last one](#answer-a-finding) | *Checks: write* | |
| [Threads resolved once their finding is closed](#answer-a-finding) | *Checks: write* and *Contents: write* | |
| [A check that fails on a blocked change](#a-check-that-fails-on-a-blocked-change) | *Checks: write* | [`acting`](settings.md#acting-on-the-verdict) |
| [Requests for changes](#approvals-and-requests-for-changes) | *Contents: write* | `acting`, unless the settings name the repository |
| [Approvals](#approvals-and-requests-for-changes) | *Contents: write* | `acting` |

If you add a permission later, whoever installed the App has to accept it on GitHub before it takes effect.

### Start a review

| You | Panel |
|---|---|
| Open a pull request, push to it, reopen it or mark it ready | Reviews it, unless it is a draft |
| Comment `/panel`, alone on the first line | Reviews it as it stands, drafts and other people's pull requests included |

The repository's owner, members and collaborators can do either, the first on their own pull requests. A new push or `/panel` cancels the review already running. For reviews only on request, leave out the workflow's `pull_request_target` trigger.

With *Issues: write*, Panel reacts with 👀 to the comment once the review has started. That permission also allows editing and closing issues; GitHub has no smaller one for a reaction.

<img src="../assets/github-eyes.png" width="628" alt="A comment that says /panel, with a 👀 reaction.">

### A review, with findings on their lines

One review under the App's name: the verdict, what matters most, and any risk for a person to weigh.

<img src="../assets/github-review.png" width="636" alt="Panel's review of a pull request. Its verdict is Blocked, and it lists one blocking finding with its file and lines.">

Each finding gets a thread on its lines, where GitHub allows, with the problem, its impact and a remedy.

<img src="../assets/github-finding.png" width="596" alt="A thread on four lines of a workflow file. Panel's finding there is an advisory about security.">

### Answer a finding

| You | At the next review, Panel |
|---|---|
| Push a fix | Replies on the finding's thread that it is fixed |
| Reply on the thread of a finding or a risk | Withdraws it if the code or the repository's documents show you are right, and otherwise answers why it still holds |
| Resolve the thread of someone else's pull request | Takes the finding or risk as settled |
| Resolve a thread on your own pull request | Checks it again, and says so if it still holds |

A reply does not start a review: push, or comment `/panel`. Panel reads replies from the pull request's author and from people who can write to the repository.

<img src="../assets/github-reply.png" width="596" alt="A resolved thread. Panel raised a risk, the author replied, and Panel answered that it is no longer a risk.">

Without *Checks: write*, every review starts over and reads no replies. With it, Panel keeps its record of each review in a check named "Panel". Anyone who can read the repository's checks can read the record. GitHub deletes it with other checks, after 90 days by default.

With *Contents: write* too, Panel resolves the thread, as here. Without it, Panel replies and collapses its own comment.

### Ask a question

Comment `/panel` and a question on the pull request, such as `/panel why is this retried?`. Panel reads the code and answers in a new comment, with links to the lines it rests on. Ask a follow-up the same way: Panel sees the questions and answers before it.

<img src="../assets/github-question.png" width="636" alt="Panel's answer to a question on a pull request. It quotes the question, answers no, explains why, and links to the lines of code.">

An answer leaves the verdict as it is. Panel answers and then starts a review when you ask for one, when you argue against an open finding or a risk Panel raised, or when it finds a new problem while answering. Whoever can start a review can ask, if they can write to the repository.

### A check that fails on a blocked change

The "Panel" check fails when the change is blocked. Make it a required check to stop the merge, once you have read [what it does for each verdict](#when-panel-acts-on-its-verdict).

<img src="../assets/github-check.png" width="820" alt="The Panel check on a pull request, failed because the change is blocked.">

### Approvals and requests for changes

Panel approves a change it finds approvable, and requests changes on one it blocks. Both count toward what the branch requires, [where its rules allow that](#when-it-only-comments).

<img src="../assets/github-approval.png" width="636" alt="Panel's review approving a pull request, with the verdict Approvable, with advisories.">

**Leave *Contents: write* off unless you need it.** GitHub counts only reviews from an App that has it, but it also lets anyone who steals the App's key push to unprotected branches.

## Set it up

**1. Create a GitHub App** and install it on the repository. The App is only Panel's account: [the workflow](#run-it-in-github-actions) is what runs Panel. Give it *Pull requests: write*, *Contents: read*, and the permissions for [what else you want](#what-you-can-get). For an organization's repositories, create it in the organization, so that it does not depend on one person's account.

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

[Panel's own workflow](../../.github/workflows/panel-review.yml) reviews a pull request [when someone starts a review](#start-a-review), and [answers questions](#ask-a-question). To use it in yours:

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
