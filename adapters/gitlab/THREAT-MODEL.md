# GitLab adapter threat model

The GitLab adapter reads a merge request and publishes Panel's review, through an account that only Panel uses. This covers that account's access and the CI job that runs Panel. [Panel's threat model](../../THREAT-MODEL.md) covers the review itself, and the [setup guide](../../docs/configuration/gitlab.md) says how to set up what this asks for.

```text
Job from the default branch, started by the project's webhook
  ├── model key ─────────▶ Panel ──▶ model provider
  └── account's token ───▶ panel-gitlab ──▶ GitLab: summary, threads, check, approval
                                ▲
Merge request: code, CI file, issues, comments (untrusted)
```

## What the account's access allows

The token needs the `api` scope, which allows everything the account's role does, far more than Panel uses.

| Role | What Panel uses it for | What a stolen token could do |
|---|---|---|
| Reporter | Reviews, threads and answers | Comment as Panel, and forge its record |
| Developer, optional | The check, approvals and requests for changes | Push to any branch that is not protected, and approve with effect |

Unlike GitHub's, this token is long-lived and nothing revokes it when Panel stops. Give it an expiry date, and keep the role no higher than needed: the adapter does not warn about one that is.

## Threats

### Stealing the keys

| | Threat | What is done | What remains |
|---|---|---|---|
| GL-01 | A merge request changes the CI file, and its code runs beside the keys | The [example job](panel-review.gitlab-ci.yml) runs only when its trigger is called, never in a merge request's own pipeline, and only fetches that merge request's commits. It pins its image and Panel's checksum | Whoever calls the trigger names the branch, and the job does not check it. Have the webhook name the default branch, and make both keys protected variables. An ordinary merge request pipeline is not safe, even one a maintainer starts for a fork. The pins have to be updated by hand |
| GL-02 | The webhook's trigger token leaks | | Treat it as a key to both secrets: with it, someone can start the job with variables of their own. Set *Minimum role to use pipeline variables* to no one |
| GL-03 | The account's token leaks, or reaches another server | It goes only to the instance the operator named, over HTTPS, and is never logged | The job's own copy stays until the job ends |
| GL-04 | Text in a review runs as a GitLab command | All text from the change is escaped, and no line starts with a slash | A new kind of command in GitLab would need the same care |

### Faking or hiding a review

| | Threat | What is done | What remains |
|---|---|---|---|
| GL-05 | Someone forges or edits an earlier review to hide a finding | Panel knows its own comments by its account, and counts none that anyone else edited last. Without a usable record, the whole change is reviewed | Whoever uses the account can forge both. An edit to one of Panel's replies can keep it from replying again, but cannot close a finding |
| GL-06 | Someone settles a finding who should not, or GitLab does it by itself | GitLab says who resolved a thread. The author and programs settle nothing. A thread that GitLab resolved because a push outdated it does not count | That is known only from a note GitLab adds. Anyone else who can resolve threads can settle a blocking finding |
| GL-07 | A lost connection, or two reviews at once, leave half a review or a mixed one | Threads are prepared as drafts and published together, and a retry adds only what is missing | Two reviews of one merge request at once can still take or delete each other's drafts. The job does not prevent that |
| GL-08 | A missing role hides issues or comments, and the review looks complete | The adapter says what it cannot read, and a failed read is never taken as empty | Panel does not read whether the pipeline passed |
| GL-09 | A review shows people an issue they may not see | Confidential issues, issues from other projects and internal comments are left out | `--include-confidential` takes them in, and Panel's record then holds their full text for every reader |

### Merging what should not be

| | Threat | What is done | What remains |
|---|---|---|---|
| GL-10 | An approval counts for code Panel has not seen | The change is checked just before the review is posted. GitLab refuses an approval for a commit that is no longer the latest | A request for changes names no commit, so one can land on a push made in that moment. Keep *Remove all approvals when commits are added* on |
| GL-11 | A change is merged despite the check | The check fails on a blocked change, in the merge request's own pipeline. Panel lifts only failures it set | It stops a mistake, not intent: any Developer can set a check of the same name, or start a pipeline without one. GitLab has no neutral status, so a failed check passes once its blocking findings are closed, even if a person is needed or the review is incomplete. It is set only after the review, forks get none, and it needs *Pipelines must succeed* |
| GL-12 | Panel's threads or requests hold up a merge, or stop nothing | It approves and requests changes only where GitLab says that affects merging | Where every thread must be resolved, its advisory ones count too. Anyone who can merge can bypass a request for changes. Neither action has been tried on a paid plan |

### Running up the bill

| | Threat | What is done | What remains |
|---|---|---|---|
| GL-13 | Strangers start reviews | The adapter checks each event, and that a person with at least the Developer role caused it. Comments start nothing | Whoever holds the trigger token can claim to be one. Every merge request event starts a short pipeline, and nothing limits how many reviews run |
