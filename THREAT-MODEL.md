# Panel threat model

Panel examines changes that may be hostile, with a model, and records a verdict that others may use to decide whether to merge. What protects it is that the change under review never controls the review.

This covers Panel itself. Each adapter has its own model, for the access it holds on its host: [GitHub](adapters/github/THREAT-MODEL.md), [GitLab](adapters/gitlab/THREAT-MODEL.md) and the [terminal](adapters/terminal/THREAT-MODEL.md). So does the [Codex companion](cmd/panel-codex/THREAT-MODEL.md), which runs a coding agent on the operator's machine. The [HLD](docs/HLD.md) states the invariants these controls serve.

To report a weakness, see [Contributing](CONTRIBUTING.md#reporting-a-security-issue).

## Who is trusted

```text
  The change: code, description, issues, comments          untrusted
                   │
                   ▼
  ┌────────────────────────────────────────────┐
  │ Panel, with the operator's settings        │ ◀──▶ Model provider
  │                                            │      sees the code,
  │ personas ─▶ findings ─▶ Gate ─▶ verdict    │      answers untrusted
  └─────────────────────┬──────────────────────┘
                        │ surface protocol
                        ▼
                  Surface adapter ◀──▶ Code host
                  holds the host's credential
```

- **The attacker** is usually the author of a change, who controls its code, paths and description, and perhaps its issues and comments. They may want a false approval, a hidden finding, a leaked secret or a wasted budget. A model that misbehaves counts as one too.
- **The operator** is trusted: whoever installs Panel and writes its settings. So are the machine it runs on, its Git, the adapters they chose, and the host's word on who someone is.
- **The target branch** is trusted for the repository's rules, and so is whoever can merge to it.

An approvable verdict says what the review found. It does not prove that a change is correct or safe.

## Threats

Each row says what Panel does about a threat, and what remains for the operator or is accepted. In every model, an empty cell means that nothing is done, or that nothing remains.

### Taking over the review

| | Threat | What Panel does | What remains |
|---|---|---|---|
| P-01 | The change replaces Panel, its settings or an adapter | Only the operator's settings choose programs, by absolute path. A repository's rules cannot | Build or download Panel from a source you trust, and never from the change. Releases are not signed, so pin their checksum |
| P-02 | The change makes Panel run a command or read the operator's files | Personas read only the revisions under review, through Git, and have no shell | Git parses hostile objects, so keep it patched. Its own configuration must be trusted |
| P-03 | The author loosens the rules, or hides files from the review | Rules come from the base revision. Changing them raises a risk, and breaking them blocks. What a rule left out is listed | A rule that excludes too much does so for everyone |
| P-04 | The change runs while keys are in reach | Panel never builds or runs it | The job around Panel must not either |

### Misleading the review

| | Threat | What Panel does | What remains |
|---|---|---|---|
| P-05 | Text in the change talks a persona out of a finding, or into skipping work | Material is marked as such. Personas work separately, and the Gate decides the verdict by rules | A model can still be persuaded, or miss a defect. Where Panel may approve, that can end in an approval |
| P-06 | Part of the change goes unexamined, or a finding is lost or softened on the way | Every hunk is accounted for. A finding must cite code its persona read, and its severity is checked when findings are combined. What fell short makes the review incomplete, never approvable | Reading code is not the same as judging it correctly |
| P-07 | A false but convincing reply closes a finding or a risk | Only the lens that raised a finding answers for it, citing code it has read. Only the author and people who can write to the repository are heard. A risk the rules raised cannot be argued away | Whether the code bears the reply out is the model's judgement. The author alone can talk away a finding, or a risk the Scout raised. Panel's reason stays on the thread for people to check |
| P-08 | A forged record of an earlier review hides a finding | The record is read only from where Panel's own identity stored it. If it is missing or unusable, the whole change is reviewed | `--previous` trusts whoever passes it. What an earlier review missed is not looked for again until the change moves |

### Misusing the verdict

| | Threat | What Panel does | What remains |
|---|---|---|---|
| P-09 | A model's answer approves a change, or does something else on the host | No model output reaches an adapter as an action. Approving and failing the check are off until the operator turns them on. Requesting changes is on for every repository named in the settings, until turned off | The adapter carries actions out, so it must be one you trust |
| P-10 | The change moves during the review, or an older review replaces a newer one | Panel checks both just before it publishes, and publishes nothing if either happened | Where the adapter keeps no record, Panel cannot tell that another review was published. Two published within the same seconds can both go out. An approval can outlast a push unless the host removes it |
| P-11 | Someone takes "a review was recorded" as leave to merge | The verdict, and every condition that holds, is in the artifact. An incomplete review says so | Exit status 0 means only that a review was recorded. A merge policy must read the verdict |
| P-12 | A faulty or hostile adapter causes a wrong publication | Messages are checked against the protocol, with limits on time and size. A failed read is never taken as empty | A hostile adapter already holds the host's credential |

### Leaking and spending

| | Threat | What Panel does | What remains |
|---|---|---|---|
| P-13 | The model's key or the host's credential leaks | Settings name where a key is, and a key written there is refused. A key file is deleted once read. An adapter gets only the variables it is allowed, never the model's key, and what it logs is masked | Other programs of the same user can read Panel's memory. Git inherits Panel's environment, so prefer a key file to a variable. A provider's address may be plain HTTP, which would expose the key and the code |
| P-14 | Private code leaks | Transcripts are off by default. Files Panel writes are for their owner only | The provider receives the code, and its own terms decide what it keeps. Panel's record on a host holds the whole review, encoded but not encrypted. Excluding a file does not keep it from being read |
| P-15 | A change, or repeated requests, run up the bill | Each review and each question has limits on tokens and time | The last turns can go slightly over. Nothing limits how many may be started, so set a spending limit at the provider |
| P-16 | Codex acts on the operator's machine, or its sign-in is misused | It gets Panel's tools alone, and Panel never reads the sign-in | See [its own model](cmd/panel-codex/THREAT-MODEL.md). Use it on your own machine only, never in CI |

## What the operator does

- **Keep the keys away from the change.** Give them only to the job that runs Panel, and run the change's tests in another.
- **Protect what Panel trusts:** its settings, its programs, and the branch that holds the rules.
- **Limit the damage:** a spending limit at the provider, a time limit on the job, and disposable machines where you can.
- **Keep a person in the loop.** On a branch that needs one approval, Panel's alone is enough to merge. If you do not want that, require a second.
