# The command

```sh
panel review --settings panel.yaml
```

This reviews the commits on the checked-out branch that `main` does not have, and prints the review. Keep `panel-terminal`, which does the printing, beside `panel`, as in a release.

For [local reviews with Codex](settings.md#codex), keep `panel-codex` there too. The review command is the same.

## What to review

| Flag | What it does |
|---|---|
| `[head]` | The commit to review, given after any flags. The checked-out one by default |
| `--target <branch>` | The branch the change is reviewed against. `main` by default |
| `--staged` | Also review what is staged. The branch, the index and the working tree are not touched |
| `--description <file>` | What the change sets out to do. The commit messages by default |
| `--previous <file>` | Start from an earlier review of the same change, as `--artifact` wrote it. Its open findings are checked again, not raised twice. If the change has not moved since, its code is not examined again |

## What it uses and writes

| Flag | What it does |
|---|---|
| `--settings <file>` | The [settings](settings.md). The `PANEL_SETTINGS` environment variable by default |
| `--report <file>` | Also write the review as Markdown, in a file only its owner can read |
| `--artifact <file>` | Also write the review as JSON, in a file only its owner can read |
| `--log-level <level>` | The least severe log line to show. `warn` by default |

To keep a transcript, set [`transcripts.directory`](settings.md#everything-else) in the settings. Panel prints the file's path after the review. The transcript contains code from the repository, including files read during the review.

## On a code host

Set up [GitHub](github.md) or [GitLab](gitlab.md) first.

| Flag | What it does |
|---|---|
| `--surface <name>` | The code host the change is on, as the settings name it |
| `--repository <name>`, `--change <name>` | Which change, such as `acme/shop` and `42` |
| `--request <name>` | The comment that asked for the review, such as `4051`, to mark as seen |

## Answering a question

```sh
panel answer --settings panel.yaml --surface github --repository acme/shop --change 42 --message 4051
```

This answers one question about a change, on the change. `--message` is the comment that asks it. Panel answers only people who can write to the repository, and answers each comment once. An answer closes no finding and leaves the verdict as it is. It needs the change's commits and its target branch in the checkout, as a review does.

A question can call for a review, by asking for one or by arguing against an open finding or a risk the Scout raised, and so does a new problem Panel finds while answering. The answer then says that a review is starting, and the same command runs it. `--artifact` writes that review's result, as it does for `panel review`.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | A review was recorded, whatever its verdict. This includes one not published because the change moved while it ran. For `panel answer`: the question was answered, or was not one to answer |
| 1 | Nothing was reviewed or answered, or publishing failed. For `panel answer`, also when the question was answered but the review it started failed |
| 2 | The command was misused |
