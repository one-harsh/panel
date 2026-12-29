# A repository's rules

A repository has two files of its own: `.panel.yaml` for rules, and `REVIEW.md` for guidance in prose. Panel reads both from the target branch, never from the change, so **a change cannot loosen the rules it is reviewed under**.

## Rules in `.panel.yaml`

It goes at the repository's root:

```yaml
version: 1
lenses:
  off: [intent_and_scope]
never_skip:
  - {paths: ["billing/**"], lenses: [correctness, tests]}
exclude:
  - {paths: ["docs/archive/**"], reason: kept for reference}
risk:
  - {paths: ["deploy/**"], reason: changes production}
```

| Field | What it does |
|---|---|
| `lenses.off` | Lenses not used here, where the operator allows it |
| `never_skip`, `exclude`, `risk` | As in the [settings](settings.md#rules-for-every-repository) |
| `acting: on` or `off` | Whether Panel [acts on its verdict](settings.md#acting-on-the-verdict), where the operator leaves it to the repository |
| `request_changes: true` or `false` | Whether Panel requests changes on a blocked change, where the operator allows it |

- **A rule the operator does not allow is not applied,** and the review says so.
- **A file Panel cannot read, or that holds a field it does not know, stops the review.** A change that would leave it that way is blocked.

### What is left out

- A file that a `never_skip` rule covers is never excluded.
- A renamed file is excluded only if both its old and new paths are.
- Panel also leaves out files already marked as generated before the change, with a "DO NOT EDIT" header or `linguist-generated` in `.gitattributes`.

### What always needs a person

Whatever the review finds, a person must approve a change to:

- `.panel.yaml` or any `REVIEW.md`;
- the operator's settings, if that file is in the repository;
- a file that a `risk` rule names, even if the file is excluded.

## Guidance in `REVIEW.md`

It tells reviewers what matters in this project: what to look at, and which conventions to hold a change to. One at the root covers every file. One in a directory covers the files under it, and wins there where the two differ.

- **It can make a review stricter, never more lenient.** It can raise a finding to blocking, but cannot lower one or leave part of a change unexamined. To leave files out, use `exclude`.
- **A review follows at most 20 KiB of it.** Past that, the deepest directories' guidance is left out first. The review names the files it left out, and needs a person.

Panel also reads files such as `AGENTS.md`, but only as a description of the project, not as instructions.
