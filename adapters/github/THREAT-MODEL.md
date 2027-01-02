# GitHub adapter threat model

The GitHub adapter reads a pull request and publishes Panel's review, through a GitHub App that only Panel uses. This covers that App's access and the workflow that runs Panel. [Panel's threat model](../../THREAT-MODEL.md) covers the review itself, and the [setup guide](../../docs/configuration/github.md) says how to set up what this asks for.

```text
Workflow from the default branch
  ├── model key ─────▶ Panel ──▶ model provider
  └── App's key ─────▶ panel-github ──▶ GitHub: review, threads, check, approval
                            ▲
Pull request: code, title, issues, comments (untrusted)
```

## What the App's access allows

The App's private key is the most sensitive secret here: it opens every repository the App is installed on. The adapter uses it to get a token for one repository, which lasts at most an hour and is revoked when the adapter stops. A run that is killed leaves its token alive until then.

| Permission | What Panel uses it for | What a stolen token could do |
|---|---|---|
| `contents: read` | The repository, and the change under review | Read its code |
| `pull_requests: write` | Reviews, threads and answers | Edit pull requests, and review as Panel |
| `checks: write` | Panel's record and its check | Forge both |
| `contents: write`, optional | Resolving and reopening its own threads. It also makes GitHub count Panel's approvals | Push to any branch not protected from the App, and approve with effect |
| `issues: read`, and `checks: read` with `statuses: read`, optional | The issues a change closes, and its CI results | Read them |
| `issues: write`, optional | The 👀 on a comment | Edit or close any issue |

Grant the optional ones only for what they add. With `contents: write`, protect every branch that matters, and do not let the App bypass its rules.

## Threats

### Stealing the keys

| | Threat | What is done | What remains |
|---|---|---|---|
| GH-01 | A pull request changes the workflow, or has its code run beside the keys | The workflow, the settings and Panel come from the default branch. The pull request's commits are only fetched | Never build or test the pull request in that job. Allow `pull_request_target` for this workflow alone |
| GH-02 | The App's key leaks | The adapter reads it from a file, which it deletes | A key passed in a variable stays in the environment for the whole run. If it leaks, replace it and check every repository the App is on |
| GH-03 | A token leaks, or reaches another server | It goes only to GitHub, over HTTPS, and is never logged | See the table above |
| GH-04 | A branch name or a comment runs as a command in the workflow | The workflow passes on numbers, never text | Keep it so in your own copy |

### Faking or hiding a review

| | Threat | What is done | What remains |
|---|---|---|---|
| GH-05 | Someone forges or edits an earlier review to hide a finding | Panel knows its own reviews by its App's account id, and reads its record only from a check its App made. A thread whose first comment was edited counts for nothing | Whoever holds the App's key can forge both. An edit to one of Panel's replies can keep it from replying again, but cannot close a finding |
| GH-06 | Someone settles a finding who should not | GitHub says who resolved a thread and who can write. The author and programs settle nothing by resolving | Anyone else who can write to the repository can settle a blocking finding. A program using a person's account counts as that person |
| GH-07 | Text in a review notifies people, links somewhere or starts another program | All text from the change is escaped | |
| GH-08 | A lost connection leaves half a review, or two | A review is posted whole or not at all, and a retry looks for it first | The record comes second, so a review can stand without one. The next then covers the whole change |
| GH-09 | A missing permission hides comments or rules, and the review looks complete | The adapter says what it cannot read. If GitHub does not answer, the review stops | If GitHub refuses to show the rulesets, only branch protection counts |

### Merging what should not be

| | Threat | What is done | What remains |
|---|---|---|---|
| GH-10 | An approval counts for code Panel has not seen | The change is checked just before the review is posted, and the review names its commit | GitHub keeps counting an approval after a push. Turn on *Dismiss stale pull request approvals*. It does not cover a rebase that leaves the diff the same |
| GH-11 | The check passes although the review failed or fell short | The check fails on a blocked change, and passes only on an approvable one | It is neutral when a person is needed or the review is incomplete, which GitHub accepts as passing, and a failed run sets none. If you require the check, require an approval too |
| GH-12 | Another App sets a check named "Panel" | | Where the check is required, name Panel's App as its source |
| GH-13 | Someone turns acting on who should not | Only the operator's settings can, or the target branch's rules where the operator allows it. Panel never approves a change to either | Panel does not know which workflow runs it. Add a `risk` rule for that file |
| GH-14 | Panel gives an approval it cannot take back | It approves only where the branch's rules let it dismiss its own | If the rules change later, the next review says that a person has to dismiss it |

### Running up the bill

| | Threat | What is done | What remains |
|---|---|---|---|
| GH-15 | Strangers start reviews or ask questions | Only the owner, members and collaborators can. A new review cancels the last one | Questions cancel nothing and have no limit on how many run at once, and each can start a review. Text in the change could talk Panel into a needless one |

The workflow pins the actions it uses, so a moved tag cannot run beside the keys. Nobody updates those pins automatically, so fixes have to be taken by hand.
