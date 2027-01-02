# GitLab

Panel reviews a merge request through `panel-gitlab`, a separate program. It can also approve, request changes and block a merge.

To set it up for several projects at once, read [Managing Panel](managing.md) first.

- [What you can get](#what-you-can-get)
- [Set it up](#set-it-up)
- [Run it in GitLab CI](#run-it-in-gitlab-ci)
- [Block a merge](#block-a-merge)
- [Approve and request changes](#approve-and-request-changes)
- [What Panel leaves out](#what-panel-leaves-out)

If Panel does something you did not expect, see [Questions and corner cases](../faq.md).

## What you can get

Panel works through a GitLab account that only it uses. The account always needs the Reporter role on the project, and an access token with the `api` scope. The rest depends on what you want:

| You get | The account also needs | You also turn on |
|---|---|---|
| [Reviews started by a push, or by requesting one](#start-a-review) | | [The job](#run-it-in-gitlab-ci) |
| [👀 on the merge request, once the review starts](#start-a-review) | | `--request`, as in the job |
| [A review, with findings on their lines](#a-review-with-findings-on-their-lines) | | |
| The issues a merge request closes, read as part of the review, [except confidential ones](#what-panel-leaves-out) | | |
| [Answers to your replies, and reviews that follow up on the last one](#answer-a-finding) | | |
| [A check that fails on a blocked change](#block-a-merge) | Developer | [`acting`](settings.md#acting-on-the-verdict), and "Pipelines must succeed" |
| [Requests for changes](#approve-and-request-changes) | Developer, on Premium or Ultimate | `acting`, unless the settings name the project |
| [Approvals](#approve-and-request-changes) | Developer, on Premium or Ultimate | `acting` |

A Developer's token can also push to branches that are not protected.

### Start a review

| You | Panel |
|---|---|
| Open a merge request, push to it, reopen it or mark it ready | Reviews it, unless it is a draft |
| Request a review from Panel's account | Reviews it as it stands, drafts included |

You need at least the Developer role. A comment does not start a review, and Panel does not answer questions on GitLab yet. Panel adds a 👀 reaction to the merge request when the review starts, and leaves it there.

<img src="../assets/gitlab-eyes.png" width="636" alt="A merge request with a 👀 reaction under its description.">

### A review, with findings on their lines

- **One summary comment** gives the verdict, what matters most, and any risk for a person to weigh. It also hides Panel's record of the review, which anyone who can read the merge request can read, and which emails about the comment can show as text. Panel removes the record once a later review is out. If anyone else edits the comment first, the next review covers the whole change.
- **Each finding gets a thread** on its lines, or on the nearest place the diff shows. A thread that is not on exactly what its finding is about says so first. The summary sets out an advisory finding about no changed file, and any finding whose thread GitLab does not take.

<img src="../assets/gitlab-review.png" width="636" alt="Panel's review of a merge request. Its verdict is Blocked, and it lists one blocking finding with its file and lines.">

<img src="../assets/gitlab-finding.png" width="636" alt="A thread on two lines of a Python file. Panel's blocking finding there says that an order of exactly ten items gets no discount.">

**If the project merges only once every thread is resolved,** it waits for Panel's too, advisory ones included.

### Answer a finding

| You | At the next review, Panel |
|---|---|
| Push a fix | Replies on the finding's thread that it is fixed, and resolves it |
| Reply on the thread of a finding or a risk | Withdraws it if the code or the repository's documents show you are right, and otherwise answers why it still holds |
| Resolve the thread of someone else's merge request | Takes the finding or risk as settled |
| Resolve a thread on your own merge request | Checks it again, and reopens the thread if it still holds |

After you reply, push or request a review from Panel's account. Panel reads replies from the merge request's author and from people with at least the Developer role.

<img src="../assets/gitlab-reply.png" width="636" alt="Replies on a finding. The author says that they added a test, Panel answers why the finding still holds, and after a better test it says that the finding is fixed.">

## Set it up

**1. Create an access token** with the `api` scope, for an account that only Panel uses, such as a [service account](https://docs.gitlab.com/user/profile/service_accounts/). Give the account the role that [what you want](#what-you-can-get) needs. Reviews appear under its name. The account is only who Panel posts as: [the job](#run-it-in-gitlab-ci) is what runs Panel.

**Use the account for nothing else.** GitLab publishes all of an account's draft comments together, so Panel does not publish a review with new threads or replies while the account has a draft that someone else wrote. Panel also takes back any approval the account gave, once a review does not support it.

**2. Add the adapter to the [settings](settings.md):**

```yaml
surfaces:
  gitlab:
    command: [/opt/panel/bin/panel-gitlab, --token, "[file:/run/panel/token]"]
    timeout: 2m
```

If the instance is not GitLab.com, add its address to the command: `--base-url, "https://gitlab.example.com"`.

**The adapter deletes the token file once it has read it,** so give each run a fresh copy. To use a variable instead, write `"[env:NAME]"` and list it in the surface's [`environment`](settings.md#code-hosts).

**3. Review a merge request,** from a checkout that has its head, its merge base and its target branch:

```sh
panel review --settings panel.yaml --surface gitlab \
  --repository group/project --change 42
```

## Run it in GitLab CI

This job uses a model API key. Use [Codex with ChatGPT sign-in](settings.md#codex) for local reviews only.

[An example job](../../adapters/gitlab/panel-review.gitlab-ci.yml) reviews a merge request [when someone starts a review](#start-a-review). It runs on the default branch, started by a webhook, so a merge request cannot change the job that holds the keys. To set it up:

1. **Add the job** to `.gitlab-ci.yml` on the default branch, with the [release of Panel](https://github.com/one-harsh/panel/releases) it downloads and that archive's checksum.
2. **Add the settings** as `.gitlab/panel.yaml`, set up as above but with the job's own paths: `[/panel/panel-gitlab, --token, "[file:/panel/token]"]`.
3. **Keep the default branch protected, and add two CI/CD variables,** both protected and masked. Pipelines on unprotected branches, where a merge request's own `.gitlab-ci.yml` runs, then cannot read them.
   - `PANEL_GITLAB_TOKEN`, of type File: the access token.
   - `REVIEW_API_KEY`: the model provider's key.
4. **Forbid pipeline variables.** In *Settings > CI/CD > Variables*, set *Minimum role to use pipeline variables* to `no_one_allowed`. Otherwise whoever holds the trigger token from the next step can use variables of their own to take both keys.
5. **Create a pipeline trigger token,** as a member who may run pipelines on the default branch. The job runs as that member. Keep the token secret, since whoever holds it can start pipelines.
6. **Add a webhook** for merge request events alone, with the token masked in its URL:

   ```
   https://<your GitLab instance>/api/v4/projects/<project id>/ref/<default branch>/trigger/pipeline?token=<trigger token>
   ```

**The job holds both keys, so never build or run the merge request's code in it.**

- **Every merge request event starts a pipeline.** One that asks for no review ends early, and its log says why.
- **Wait for a running review to finish** before you ask for another of the same commit, or [you pay for both](../faq.md#why-did-panel-post-two-reviews-of-the-same-commit).

## Block a merge

Panel can set a check named "Panel" on the commit it reviewed, on every GitLab plan. To have it block a merge:

1. **Turn on [`acting`](settings.md#acting-on-the-verdict)** for the project.
2. **Give Panel's account the Developer role,** the lowest that may set a check.
3. **Select "Pipelines must succeed"** in *Settings > Merge requests*. The check joins the merge request's pipeline, and fails it.

<img src="../assets/gitlab-check.png" width="636" alt="A merge request that cannot be merged, because its pipeline failed on a blocked change.">

| Verdict | The check |
|---|---|
| Approvable | Passes |
| Blocked | Fails |
| Needs a person, or incomplete | Is not set. If it failed on the same commit before, it now passes |

**What it does not stop:**

- **A merge before the review is out.** The check is only set then, so a merge request whose own pipeline has passed can already be merged, and auto-merge does not wait.
- **A Developer who means to merge.** GitLab lets any Developer set a check of the same name, or run a new pipeline that has none.
- **A merge request from a fork,** which gets no check, since its pipelines run in the fork.

A commit with no pipeline gets one that holds only the check.

## Approve and request changes

On GitLab Premium and Ultimate, Panel can also approve a merge request, and request changes on it. On the Free plan neither affects merging, so Panel does neither, and the check is what blocks.

| Verdict | What Panel does |
|---|---|
| Approvable | Approves, with [`acting`](settings.md#acting-on-the-verdict) on |
| Blocked | Requests changes, in every project named in the settings unless you turn that off |
| Needs a person, or incomplete | Neither |

Each review takes back what the last one did and this one does not support.

**Panel's account needs the Developer role.** To count towards an approval rule, it must also be one of the rule's approvers.

Panel does not approve:

- **where the merge request requires no approval;**
- **where the project asks people to sign in again to approve,** which a token cannot do.

It neither approves nor requests changes on a merge request its own account opened, or where GitLab does not let the account approve. The adapter's log says which of these applies.

**Keep "Remove all approvals when commits are added to the source branch" on,** in *Settings > Merge requests*. Otherwise an approval still counts after a push until the next review is out.

Anyone who can merge can bypass a request for changes. Panel does not repeat one that still stands, so the bypass stays.

## What Panel leaves out

Panel leaves out issues and internal comments that some readers of the merge request cannot see. `--include-confidential`, in the adapter's command, takes them in.

Everyone who can read the merge request can then read those issues, because Panel's record holds their full text, and a finding may quote either.
