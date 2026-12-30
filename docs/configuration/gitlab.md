# GitLab

Panel reviews a merge request through `panel-gitlab`, a separate program. It can also approve, request changes and block a merge.

To set it up for several projects at once, read [Managing Panel](managing.md) first.

- [Set it up](#set-it-up)
- [Run it in GitLab CI](#run-it-in-gitlab-ci)
- [What Panel posts](#what-panel-posts)
- [Block a merge](#block-a-merge)
- [Approve and request changes](#approve-and-request-changes)
- [What Panel leaves out](#what-panel-leaves-out)

## Set it up

**1. Create an access token** with the `api` scope, for an account that only Panel uses, such as a [service account](https://docs.gitlab.com/user/profile/service_accounts/). Give the account the Reporter role on the project, or Developer if Panel is to [block a merge](#block-a-merge), or to [approve or request changes](#approve-and-request-changes). A Developer's token can also push to branches that are not protected. Reviews appear under its name.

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

[An example job](../../adapters/gitlab/panel-review.gitlab-ci.yml) reviews a merge request when:

- it is opened, reopened or marked ready;
- commits are pushed to it;
- someone requests a review from Panel's account, which is also how a draft gets one.

Only a person with at least the Developer role starts a review. The job runs on the default branch, started by a webhook, so a merge request cannot change the job that holds the keys. To set it up:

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
- **Wait for a running review to finish** before you ask for another of the same commit, or both may open the same threads.

## What Panel posts

- **A 👀 reaction on the merge request** when a review starts. It needs `--request` in the job, and stays after the review.
- **One summary comment.** It also hides Panel's record of the review, which anyone who can read the merge request can read, and which emails about the comment can show as text. Panel removes the record once a later review is out. If anyone else edits the comment first, the next review covers the whole change.
- **A thread for each finding,** on its lines, or on the nearest place the diff shows. A thread that is not on exactly what its finding is about says so first. The summary sets out an advisory finding about no changed file, and any finding whose thread GitLab does not take.
- **A reply when a finding is fixed or withdrawn,** in the same thread, which Panel then resolves.

**If the project merges only once every thread is resolved,** it waits for Panel's too, advisory ones included.

**Use the account for nothing else.** GitLab publishes all of an account's draft comments together, so Panel does not publish a review with new threads or replies while the account has a draft that someone else wrote. Panel also takes back any approval the account gave, once a review does not support it.

## Block a merge

Panel can set a check named "Panel" on the commit it reviewed, on every GitLab plan. To have it block a merge:

1. **Turn on [`acting`](settings.md#acting-on-the-verdict)** for the project.
2. **Give Panel's account the Developer role,** the lowest that may set a check. The token can then also push to branches that are not protected.
3. **Select "Pipelines must succeed"** in *Settings > Merge requests*. The check joins the merge request's pipeline, and fails it.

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
