# Configuration

| To | Read |
|---|---|
| Review a branch in your terminal | [The command](command.md) |
| Use Codex with ChatGPT sign-in for local reviews | [Codex](settings.md#codex) |
| Decide who manages Panel, for one repository or several | [Managing Panel](managing.md) |
| Choose the model, the budget and the rules for every repository | [Settings](settings.md) |
| Give one repository its own rules or guidance | [A repository's rules](repository.md) |
| See what Panel can do on GitHub, and set it up | [GitHub](github.md) |
| See what Panel can do on GitLab, and set it up | [GitLab](gitlab.md) |
| Connect another code host | [The surface protocol](../surface-protocol.md) |

## Which file does what

| File | Whose it is | What it decides |
|---|---|---|
| The settings, such as `panel.yaml` | The operator: whoever runs Panel | The model, the budget, where reviews are published, and rules for every repository |
| `.panel.yaml`, at a repository's root | The repository | Its own rules, which add to the operator's and never loosen them |
| `REVIEW.md`, in any directory of a repository | The repository | Guidance for its reviewers, in prose |
