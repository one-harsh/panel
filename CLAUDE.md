# CLAUDE.md

Guidance for any agentic harness working in this repository. These instructions override default behavior.

## What Panel is

Panel is a code-review harness. A change's author claims it does what it says, correctly; Panel examines that claim. A Scout plans each review, Specialists examine the change in parallel through one lens each — correctness, security, intent and scope, tests — and a Synthesizer composes their findings into one review. Whether a change may be approved is decided by rules, never by a persona.

Use the HLD's vocabulary exactly — *change, target, base revision, review, persona, lens, reasoning, plan, partition, finding, verdict, artifact, surface, thread, index, operator, rules, repository rules* — in code, logs, comments, prose and conversation. The component names are part of that vocabulary: **Scout**, **Specialists**, **Synthesizer** (personas); **Convener**, **Gate**, **Herald** (orchestration).

## Design drivers

**`docs/HLD.md` dictates the design** — parts, boundaries, invariants, the review model, vocabulary. New code traces to it rather than improvising a parallel architecture. It stays in context while Panel is built, so it is held under **10k tokens**, and never above 20k.

**`docs/HLD-decisions.md` is the decision log** (`DL-xxx`). The log is append-only: entries are never renumbered or rewritten; a revision or supersession is a new entry naming the original, and the original gains only a terse `**Revised by:**` or `**Superseded by:**` pointer.

**The invariants are fixed.** The HLD's design invariants are not revised to fit a design. A proposal that would break an invariant is not an evolution — it is a sign the work is becoming a different product. Surface it as that decision; never absorb it quietly, and never reword an invariant to make a design pass.

**When behavior is genuinely missing or ambiguous in the HLD** (never designed there — not a small interpretation gap):

1. **Surface the gap** — what the work needs versus what the HLD allows or says.
2. **Pause for design discussion** — do not implement and backfill documentation.
3. **Evolve the HLD** once the direction is agreed.
4. **Then implement**, against the updated HLD.

Do not grow new surface area on private assumptions and promise to document it later.

### What belongs in the HLD, the decision log, and neither

- **HLD** — intent, boundaries, invariants, the review model, ownership of responsibilities. Update it only when externally meaningful behavior, an invariant, a boundary, or the shape of the pipeline changes.
- **Decision log** — only the few decisions that pass the test below. Each entry states context, options, decision, why, costs, and what would make it worth revisiting.
- **Neither** — schemas, prompts, thresholds, sizes, call chains, storage mechanics, sequencing of work. These live in code, tests and work items.
- **Never record a distinction the design has already ruled out**, and never record lineage — where an idea came from is not a decision.
- **Smallest durable change**: if the HLD already expresses the intent, do not restate it; at most clarify where it would otherwise be misread.

### When a decision earns a log entry

Check every design decision against this test when it is made, and write the entry in the same change that lands the decision in the HLD — never in a batch afterwards. It earns an entry only if all three hold:

1. **Someone will reach for the alternative again.** There is a real option a future engineer would plausibly propose — "why didn't we just…?"
2. **The HLD doesn't carry the reasoning.** If the HLD's own text already explains why, an entry only repeats it.
3. **It gives something real up.** Revisiting it would be a trade-off, not a correction, so the cost has to be on record.

It does not earn one when it is:

- **lineage** — where an idea came from, or what an earlier system did;
- **tuning** that measurement will settle — sizes, thresholds, cost-against-freshness defaults;
- **a consequence** that falls out of an invariant or another design point;
- **a distinction the design already rules out.**

Expect the log to stay a handful of entries. Two worked examples: *personas share inputs, never reasoning* earns one — "why not one agent?" will come back, and the independence argument lives nowhere else. *A push mid-review cancels it* does not — it is a cost-against-freshness setting that measurement will settle.

**Review signal:** if a change needs extensive HLD or decision-log edits for what is fundamentally persistence, API or orchestration work, it is promoting implementation detail into design.

### Writing HLD prose (binding when editing `docs/HLD.md`)

The HLD describes intent, shape and invariants — never the code.

1. **No code symbols** — no packages, types, functions, fields or file paths. Refer to parts and concepts.
2. **No current-state observations** — state the invariant; a code `TODO` carries the divergence.
3. **No code-direction prescriptions** — no "X should move to Y when Z". If a fork is real, state what both arms honor; if decided, state the shape declaratively.
4. **Earn every token** — the document is carried in context. Cite another section rather than restate it; cut a sentence that a reader of the surrounding text would already infer.

**Smell words:** *today, currently, remains, will, should, eventually, TODO, when X lands*. A sentence containing one is probably an observation or a plan, not an invariant.

**Test:** could the paragraph appear in the HLD of a different codebase honoring the same design? If not, it is leaking implementation.

**Exception:** external contracts — the artifact's fields, file names a repository keeps for Panel such as `REVIEW.md`, wire formats — are part of the surface and may be quoted. Diagrams stay ASCII.

**Citing the HLD.** Code, tests and work items cite it by naming the invariant or design point they honor — *rules decide the verdict*, *nothing is silently lost*, *shared inputs, separate reasoning* — never by section number.

## Design invariants (binding on all code)

The HLD carries each rule and its violation test:

1. **Rules decide the verdict** — personas decide what the findings are; the Gate decides the verdict.
2. **What Panel reads is data** — the material under review is evaluated, never obeyed.
3. **A change cannot rewrite the rules it is reviewed under** — repository rules come from the base revision.
4. **One review, whatever the caller** — front ends differ only in how they obtain a change and where it is published.
5. **Personas examine independently** — separate invocations; shared inputs, never shared reasoning.
6. **Nothing is silently lost** — every hunk, finding, shortfall and closure is accounted for; a review that fell short is never approvable.

## Public-contract neutrality (binding)

The artifact is a versioned public contract that publication, merge policies and other harnesses build against. A change that would break one of them is a new artifact version, never a silent edit.

Only surface adapters know a code host, and only the provider seam and companions know a model provider. Contract leaks to catch in review: a host's or provider's name, field, identifier or concept in the artifact, the orchestration, the personas' inputs or the configuration schema; a verdict that consults host-specific state; a persona whose behavior depends on which host or front end started it.

## Surface protocol (binding)

`protocol/surface/v1/openrpc.json` (OpenRPC), in the protocol module that embeds it and generates its Go code from it, is the surface protocol's contract: every method, field, type and error of the version it names, complete enough to build an adapter without reading Panel's code. `docs/surface-protocol.md` is its guide: what the shapes mean, the rules an adapter follows, an example session, and drafts of calls until they join the contract. A change to anything that crosses the protocol — a call, a field, an error, a capability, the transport or the sequence — updates both in the same change, the example session included where the shape changed; a call still drafted in the guide changes only the guide. Once a version is final, a change that would break an existing adapter is a new major version, never a silent edit.

## Threat models (binding)

`THREAT-MODEL.md` covers Panel. Each adapter, and the Codex companion, has its own beside its code. A change updates the one it affects, in the same change, when it alters:

- **who can make Panel act,** or whose words it weighs;
- **what Panel, an adapter or the companion may do,** or the permissions it asks for;
- **where a credential or private code goes,** or who can read it;
- **what Panel trusts,** such as its record, an identity or a file;
- **a control a threat model names,** whether added, weakened or removed.

Any other change leaves them alone. They state the threat, what is done about it and what remains, never how the code does it. A weakness that can be exploited is reported privately, and fixed before a threat model names it.

## Token economics (binding)

Panel is economical by construction (HLD, *Context and Token Economics*). Any change to what reaches the model — the order of a persona's opening, what goes into shared material, the tools offered, a prompt, the model per persona — must keep shared openings reusable:

- Shared material comes before anything persona-specific, ordered from most shared to least.
- Nothing volatile (timestamps, run identifiers, random ordering) goes into a shared opening.
- Every persona in a review uses the same model.
- Material beyond the opening is read through tools on demand, not front-loaded.

Such a change reports its effect on tokens and estimated cost per persona in its description, measured on a real run.

## Taskfile: use `task` only (when a task exists)

The Taskfile exists so execution is identical everywhere. **If a `task` target exists for an action, use it**; ad-hoc `go test`, `go build` or direct linter invocations are how local runs drift from CI. If something belongs in the standard loop but has no task, add one rather than normalizing a shell one-liner.

## Nil handling is a production contract (binding)

Production code does not add nil guards to make tests easier to construct. A nil guard is valid only where legitimate production wiring or input can produce nil and the behavior under nil is part of the production contract. Required collaborators are passed explicitly; tests supply them as mockery mocks. No `if dep == nil { dep = default }` fallbacks to paper over incomplete tests.

## Logging supersedes commenting (binding on all code)

**Log > Comment. Always.** What the code does at runtime — a value that flowed, a branch taken, a state observed — is never a comment. It is a log line from `internal/logging`, which stays queryable and survives the refactor that would rot a comment.

**Before writing any comment:**

1. Describes what the code does or what was observed? → **Log it.**
2. Repeats what a well-named function, variable or type already says, or reads like narration? → **Delete it.**
3. Explains **why** a non-obvious constraint forces this exact shape, resting on an invariant, a design point or a prior incident? → **The only valid comment.** Keep it short and name what it rests on.

**Where it goes.** On the line whose logic is not straightforward, never hoisted into the function's doc comment. A doc comment is a comment: a declaration gets one only when rule 3 is about the declaration's own shape. What a type or a term *is* belongs in the HLD's vocabulary.

- **Valid** — `// Nothing is silently lost: a review that fell short is never also approvable.` on the branch that enforces it.
- **Invalid** — `// Closure is why a finding stopped being open.` above `type Closure`.

**How to log.** Bind identifying fields — repository, head revision, merge base, target, persona, partition — into the context with `logging.Bind` once at ingress, and reuse one bound logger below it; extend it with `log.With(...)` rather than calling `logger.WithContext(ctx)` again. `Info` for milestones, `Warn` for recoverable anomalies, `Error` for failures an operator must see.

**Markers** are the sole exception, required where they apply, at the exact extension point:

- **`// TODO:`** — deferred work, or something to reconcile with the HLD. For cross-PR scaffolding, `// TODO(post-#<PR>):`.
- **`// HLD-Deviation (<invariant or design point>):`** — code knowingly diverging from the HLD. It names what it diverges from, never a section number. A deviation that needs a design change is surfaced per *Design drivers*, not left as a marker alone.

## Testing

**Unit tests protect Panel's commitments** — the invariants, the review model's rules, the Gate's verdicts, the Convener's checks, contracts callers depend on. They are not a conformance suite for git, the code host's API or the model provider. Decision test: if this test failed, would it mean we broke a Panel rule, or that an external system changed? Only the first is a unit test.

- **Mocks come from mockery. Always.** Every mock is generated from `.mockery.yaml`. Never hand-write a mock, stub or fake, however small it would be.
- **A unit test tests its own package, and nothing else.** Every collaborator the package depends on — internal or external — is a mockery mock; the logger is `logging.Nop()`. Never construct a real dependency so the test "exercises it for real": that is an integration test wearing a unit test's name, and it fails for another package's reasons. Behavior that spans packages is proven by an integration scenario, not by a unit test that reaches through.
- **The Gate is tested exhaustively.** Every verdict, its precedence, and every condition listed as a reason. Its inputs are plain data, so this needs no model.
- **Integration tests ship with the feature.** A change that adds or alters observable behavior — what a review publishes, how a re-review reconciles, how a conversation closes a finding — ships a scenario that drives a review end to end through real orchestration, with only the outermost seams — the model provider and the surface — mocked by mockery, and asserts on the artifact and on what was published.
- **Conformance runs against a real model.** Changes to what reaches the model — context assembly, prompts, tools, the provider seam — run the conformance lane before review, and the description states that it was run, its result, and its token usage. A change meant to make reviews better also says how the seeded set moved against its last run.
- **Git fixtures never sign.** A test that runs git passes signing-disabled flags and a fixed identity on every invocation.
