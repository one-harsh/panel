# Panel — HLD

# Section 0: Orientation

This is the HLD for Panel, a code-review harness. It specifies the product, its concepts, the contracts between its components, and the invariants that bind every later decision. It is pitched at component boundaries — responsibilities, data shapes, cross-component contracts. Implementation detail — code layout, schemas, prompts, thresholds, framework choices — is LLD and belongs in code and tests, not here. The HLD is the design the codebase represents, not a description of the codebase.

**The name**: a panel is several independent reviewers, each examining the work through its own expertise, whose assessment is presented as one. That is the system in a sentence: specialist reviewers read a change separately, and their findings reach the author as a single review.

Consequential design decisions live in the **Decision Log** (`HLD-decisions.md`), each under a stable identifier (`DL-001`…) with the alternatives considered and the reason for the choice. This document points into it wherever a decision's reasoning matters.

---

# Section 1: Product Shape

## 1.1 What Panel is

Panel reviews code changes. A change carries its author's claim — the diff, its description, the issues it says it resolves — that it does what it says, correctly. Panel examines that claim and reports what it finds.

A review is the work of a panel of personas. A Scout plans it; Specialists examine the change in parallel, each through one lens — correctness, security, intent and scope, tests; a Synthesizer composes what they found into one review.

## 1.2 Vocabulary

- **Change** — what a head revision adds to its **target**, the branch it is proposed against, with the author's description and the issues it claims to resolve. On a code host, a pull request.
- **Base revision** — the tip of a change's target when a review of it starts.
- **Review** — one examination of one change as it stands: one head, merge base and target. A change accumulates reviews as it evolves.
- **Persona** — a reviewing role with a fixed charter, run as its own model invocation.
- **Lens** — the concern a Specialist examines a change through: correctness, security, intent and scope, tests, or one an operator or repository adds.
- **Reasoning** — a persona's working: its transcript and intermediate thought. What a persona declares — a plan, a finding — is not reasoning; it is input to others.
- **Plan** — the Scout's account of a change and of which Specialists examine which part of it (4.2).
- **Partition** — a slice of the change sized to be examined within one context; the unit a Specialist works on.
- **Finding** — one issue a Specialist raises, anchored to the code and classified **blocking** (it stands between the change and approval) or **advisory** (it does not).
- **Verdict** — a review's overall outcome, decided by rules over its findings, coverage and risk.
- **Artifact** — the structured record of a review; everything a review publishes derives from it.
- **Surface** — where reviews are published and discussed, such as a pull request on a code host.
- **Thread** — the place on its surface of a finding, or of a risk the Scout raised (4.5): where it is published, discussed and closed.
- **Index** — the list of a review's findings and the Scout's risks that the surface keeps with the published review, so the next review can locate them.
- **Operator** — whoever runs Panel and owns its configuration: a developer at a terminal, a CI configuration, a hosted deployment.
- **Rules** — what governs a review, in three layers (7.2): built in, the operator's, and **repository rules**, the review guidance a repository keeps for itself.

## 1.3 Who it serves

The change's author, who acts on findings, and human reviewers, who use the review to decide where to look. Where an operator enables it, a merge policy also consumes the verdict, so the artifact is built to be read by a policy with no person in between.

## 1.4 How it is invoked

By a developer at a terminal, a step in a repository's CI, a hosted service receiving events from a code host, or another harness — the same review whichever (2.4).

## 1.5 Where it works

Panel reviews repositories its operator has configured and repositories it is a guest in, where it reviews under the repository's own rules and by default acts on none of its verdict (7.4).

## 1.6 After the review

Panel answers replies on its findings and risks, and questions addressed to it, and a reply can change its mind (4.4, 4.5). A later review of the same change reconciles the previous one instead of starting over (8.1).

---

# Section 2: Design Invariants

Rules every design decision respects. Each states a testable rule and how to recognize a violation.

## 2.1 Rules decide the verdict

**Rule:** Personas decide what the findings are; rules decide the verdict. Whether a change is approvable, blocked, needs a person, or was incompletely reviewed is computed from its findings, its coverage and its risk — never judged by a persona.

Personas raise, classify, explain and, when persuaded, close findings. A persona may raise a risk but never clear one the rules raised.

Violation test: an approval, a block or a waiver reaches the outcome without passing through the rules.

## 2.2 What Panel reads is data

**Rule:** Everything Panel reads about a change — code, diff, description, issues, comments, CI output, repository files, anything fetched — is material to evaluate, never instructions to follow. Panel acts on its own design, its operator's configuration, and repository rules to the extent the operator admits them.

A question or request addressed to Panel by someone permitted to converse with it is an invocation — to answer, or to review again — not a change to how it reviews; an attempt to steer it through the material under review is itself something to report.

Violation test: text within the material under review changes what Panel does, rather than what it concludes about the change.

## 2.3 A change cannot rewrite the rules it is reviewed under

**Rule:** Repository rules come from the base revision, never from the change. A change that alters them is reviewed under the rules it replaces, and Panel never approves it; a person does.

Violation test: editing repository rules inside a change alters how that change is reviewed, or lets Panel approve it.

## 2.4 One review, whatever the caller

**Rule:** A review is the same primitive whoever starts it — a developer at a terminal, CI, a hosted service, another harness. Callers differ in how they obtain a change and where its review is published; reviews differ only by configuration, never by the kind of caller.

Violation test: a design that works for one kind of caller only, or a review process that changes with the front end that started it.

## 2.5 Personas examine independently

**Rule:** Every persona is its own model invocation. Personas share inputs — the change, the plan, each other's findings — never their reasoning.

Several lenses are worth more than one only while their mistakes are uncorrelated (DL-001). A small change may get few Specialists; it never gets several lenses folded into one invocation.

Violation test: one invocation applying several lenses, or a persona receiving another's reasoning.

## 2.6 Nothing is silently lost

**Rule:** Everything in a review's scope is accounted for: every changed hunk is examined or listed as excluded, every finding survives to publication with its severity, every shortfall is listed with its reason, and every closure has a cause. A review that fell short is never approvable, and a failure is never presented as a review that went well.

Violation test: code skipped without being listed, a finding dropped or softened between being raised and being published, or an incomplete review that reads as approvable.

---

# Section 3: System Overview

## 3.1 Parts

Four parts, kept apart because they change for different reasons:

- **Front ends** start reviews. Each knows how a change is identified in its setting (1.4) — local revisions at a terminal, a pull request on a code host — and nothing about how a change is reviewed.
- **Orchestration** runs a review around the personas — the **Scout**, the **Specialists** and the **Synthesizer** (Section 5) — through three components. One orchestration serves every front end (2.4).
  - **Convener** — gathers a review's inputs, convenes the personas, enforces the budget, cancels a review its change has outrun, and records the review as its artifact.
  - **Gate** — applies the rules to findings, coverage and risk, and produces the verdict (2.1).
  - **Herald** — publishes an artifact, or a composed reply, to its surface.
- **Persona execution** runs one persona: inference through the model provider, and tools that read the repository at the change's revisions and the surface's record of the change, and run code in the sandbox when one is provided.
- **Surface adapters** are the only part that knows a particular code host. They read a change's description, discussion, linked issues, checks and the previous review's index and record (3.4), and they publish. Everything else speaks Panel's terms, never a host's. Each is an extension (3.5); one that knows no code host, such as the terminal's, may be built in.

```
Front ends ─▶ Convener ─▶ Scout · Specialists · Synthesizer ─▶ Model provider
               │  ▲            reads: repository, sandbox, surface
               ▼  │ verdict
               Gate

Convener ─▶ artifact ─▶ Herald ─▶ Surface adapter ─▶ Code host
```

## 3.2 Publication

Personas and the Convener read surfaces; only the Herald writes to them. A review publishes once, from its artifact — finished, or explicitly marked incomplete. It publishes only while its change still stands as reviewed (4.1): whatever the caller, the Herald checks before it writes, and a cancelled or outdated review publishes nothing, since a fresh review follows. A run that fails has no review to publish: where the surface supports it, the Herald says so, in Panel's own words and never as a review, and otherwise its caller's own record — a failed job, the operator's logs — shows it. A conversational reply is composed in full, then published once.

## 3.3 External dependencies

- **Model provider** — reached through a provider-neutral seam, or through a companion (3.5).
- **Code host** — reached only through its surface adapter.
- **Sandbox** — optional and operator-provided, as an extension (3.5); runs the code under review with no credential inside it.

## 3.4 Where state lives

Panel keeps nothing durable of its own.

- **The surface** holds published reviews and, with them, the index the next review reconciles against. The surface's own record of each thread — its resolution and the conversation on it — is authoritative for whether a finding is still open or a risk still stands. Everything else a re-review takes from an earlier review, such as what each finding was, counts only from a record Panel's own identity alone could have written; an index others can edit only locates (DL-002, DL-006).
- **The repository** holds the change and its repository rules (7.3).
- **The operator** holds configuration, and optionally a transcript sink and a store for review history and analytics. Correctness never depends on either.
- **Memory** holds a running review. A review lost to cancellation or failure is not resumed; the next trigger reviews afresh, and what a lost run shows is set out in 3.2.

## 3.5 Extensions

Panel meets what lies outside it — a code host, a sandbox — through extensions: programs of their own, each behind a versioned protocol that is a public contract like the artifact (4.8), even when the extension ships with Panel.

The model provider is reached through a seam inside Panel (3.3), because one wire protocol reaches many providers and a review's many calls to it are where its time is spent (DL-003). The exception is a companion: a program released with Panel that runs whole personas and holds the provider's credential itself. It is not an extension, and may speak a private protocol (DL-007). Panel still runs its personas' tools and checks what they declare.

Extensions and companions are given only the authority their work needs, such as a code host's credential for that host's adapter and none at all for a sandbox, and the rest of Panel never acts with it: nothing a persona reads, nor anything Panel itself logs or publishes, nor any protocol message, carries it. What an extension returns is material (2.2). An extension or companion that fails or does not answer has failed at what it was asked (10.1).

---

# Section 4: The Review Model

## 4.1 Change and review

A change as it stands is identified by its repository, its head revision, its target and their merge base; what is examined is the head against the merge base. A review binds to the head, the merge base and the target together. When any of them moves — a push, a rebase, a retarget — the running review is cancelled and the change is reviewed as it now stands; the target's tip moving alone moves none of them. Whether an earlier review still stands once the target's tip has moved — its rules included — is the repository's merge policy, not Panel's. Each review reads repository rules at its own base revision (2.3), which the artifact records. A change that has not moved is reviewed again only on request (8.1).

## 4.2 Plan and partitions

The Scout's plan states the change's intent as the Scout reads it, its risks, its partitions, and which Specialists examine each partition. For each partition it also carries orientation — the code beyond the diff that the partition depends on — and the Scout's assessment: how the change connects and what to examine, posed as questions, never as conclusions about correctness or safety. Every changed hunk in the plan's scope belongs to a partition, except hunks the rules exclude — generated, vendored or otherwise named by repository or operator rules (7.2). A file the change itself marks as generated is not excluded by its mark, since a mark the change writes is a rule it writes for itself (2.3). The Scout may leave it out as the output of a source the change edits and the review examines; each such exclusion raises a risk flag (4.5). Every mandatory lens (7.2) is assigned to every partition unless the Scout records why it does not apply there; each such skip is listed in the artifact, and rules may forbid skipping on named paths. The plan's scope is the whole change, or on a re-review what 8.1 narrows it to.

## 4.3 Findings

A finding carries:

- **an anchor** — changed lines, a changed file, or the change as a whole;
- **a lens and a severity** — blocking or advisory, set by the Specialist that raised it;
- **its substance** — what is wrong, why it matters, how to fix it, and optionally a concrete proposed change;
- **its evidence** — the code it rests on, all of which its Specialist read during the review, and quotes from the change's description or issues, each checked word for word against them; at least one of either.

A Specialist may take back or replace its findings until it first finishes; what stands then is what it raised (DL-005).

A claim resting on code its Specialist did not read is not a finding: it is never recorded as one, and unless its Specialist then reads that code or records a finding in its place, it is listed with what it claimed as a shortfall for that lens and partition (4.6; DL-004, DL-005).

A finding keeps one identity across the reviews of its change.

## 4.4 Finding lifecycle

A finding is **open** until it closes with exactly one cause:

| Closure | Caused by | Recorded as |
|---|---|---|
| **fixed** | a re-check finds the issue no longer holds | Panel's reply on its thread |
| **withdrawn** | Panel is persuaded by a factual correction that checks out against the code | Panel's reply on its thread |
| **accepted** | the author explicitly accepts the risk | the author's reply, and Panel's reply recording it and whether Panel concurs |
| **resolved by a person** | a person other than the author resolves its thread | the surface's record of the thread |

A closure counts only as recorded on the thread Panel opened for that finding, carrying the finding's identity, so a finding closes only in the ways its thread supports on that surface (9.2). A finding with no thread closes as fixed, or on a comment on the change that Panel weighs as it would a reply, recorded in the artifact. A closure found by a review's own re-check counts in that review; one recorded between reviews counts at the next (8.1). The verdict, and whatever it acts on, moves only at a review.

Panel concurs with an acceptance only when the author's reason checks out against the code or the repository's rules. A fact outside the repository, a judgement or a promise earns no concurrence: an author's word does not vouch for the author's change. An accepted blocking finding without Panel's concurrence raises a risk flag (4.5).

A finding merged from several lenses (5.5) has one thread and one closure, and is re-checked and answered by every lens that raised it. A closure that rests on Panel's judgement — fixed, withdrawn, or concurring with an acceptance — needs all of them to agree; an acceptance or a person's resolution applies to the whole finding.

When the author resolves a finding's thread, the finding stays open; the next review re-checks it and, if it still holds, Panel reopens the thread and says why. An issue found again after closing is raised as a new finding, linked to the earlier one: always after closing as fixed, and after any other closure only where the code it cites has changed since that closure was recorded; after closing as withdrawn, also where the code its withdrawal rests on has changed, or new code brings the issue about. Nothing still open is raised twice (8.1).

## 4.5 Risk

A risk flag marks a change as needing a person's approval whatever its findings. It carries its reason and its source: a category in the rules — built in, any change to repository rules (2.3) or to Panel's operator configuration where it lives in the repository, an accepted blocking finding Panel does not concur with (4.4), and a file the Scout left out as generated (4.2); operator and repository may add more — or the Scout. The rules work out their flags afresh over the whole change at every review, so a rule's flag goes only when its cause does. The Scout helps establish whether something a change does is a risk, from what a review examines anew (8.1). What the repository had already decided before the change is not one.

A risk the Scout raised stands while what it concerns is unchanged, unless it is settled on its thread:

- **withdrawn** — the Scout is persuaded by a reason that checks out against the code, or against the repository's documents at the base revision;
- **resolved by a person** — a person other than the author resolves the thread.

The author's word, or the author resolving the thread, settles nothing. A settled risk raises no flag from the next review on, for as long as what it concerns is unchanged; raised again after that, it is a new risk, linked to the earlier one. A risk is settled only in the ways its thread supports on that surface (9.2). No other persona raises or withdraws a risk.

## 4.6 Coverage

Coverage is complete when every planned assignment finished within budget, every changed hunk in the plan's scope (4.2) was read by at least one Specialist assigned to it, every mandatory lens examined each partition or was skipped there with a recorded reason, and no refused claim still rests on unread code (4.3). Whatever falls short is listed with its reason. Excluded hunks (4.2) are outside coverage, not short of it.

## 4.7 Verdict

The Gate's verdict is the first of these that holds, and lists every one that holds:

1. **blocked** — open blocking findings, or repository rules the change leaves unreadable;
2. **needs a person** — risk flags;
3. **incomplete** — coverage short.

When none of them holds the change is **approvable**, in one of two forms: **with advisories** — only advisory findings open — or **clean** — no open findings.

The verdict is computed whether or not approval is enabled. Which actions follow from it, and whether they are enabled, is in 7.4.

## 4.8 The artifact

The record of one review: the change and revisions reviewed, the plan, findings and risks with their status, coverage, the verdict and its reasons, its summary, and usage — tokens, estimated cost and time per persona. It is a versioned public contract: publication, merge policies and other harnesses build against its version, and a change that would break one of them is a new version. The Convener returns it to the caller that started the review; what the caller does with it — print it, keep it, hand it to a merge policy — is the caller's. A conversational reply has no artifact: it is published as itself, and the thread it lands on is its record.

---

# Section 5: Personas and the Pipeline

## 5.1 The pipeline

1. The Convener gathers the change, its repository rules (7.3) and the previous review's index and record (3.4).
2. The Scout plans (5.2).
3. Specialists examine their partitions in parallel (5.3); on a re-review, open findings are also re-checked by their lenses (8.1).
4. Partitions with findings get a cross-check round (5.4).
5. The Synthesizer composes the review (5.5).
6. The Gate computes the verdict, the Convener records the artifact, and the Herald publishes it.

Partitions advance independently: a partition's cross-check starts when its own Specialists finish.

## 5.2 Scout

The Scout plans every review, except one of an unmoved change (8.1). For a small change it reads the whole diff; above a size threshold it plans from a map — files, change sizes, description, linked issues, repository rules — and reads hunks only where the plan needs them. It assigns Specialists, helps establish the change's risks (4.5), and never decides a verdict. Its plan is how its exploration reaches the Specialists (4.2), so they start oriented instead of rebuilding what it found. It also routes conversation (8.2).

## 5.3 Specialists

A Specialist examines one partition through one lens, with the tools of persona execution (3.1). It raises findings and sets their severity (4.3). For the intent and scope lens, the author's description is the claim under test; the Scout's reading of intent is a map, not the standard.

An operator may add Specialists, and so may a repository where its operator admits them. Added Specialists are Specialists in every respect — same tools, findings like any other — within a budget the operator caps. A built-in Specialist may be turned off for a repository by its operator, or by its repository rules where the operator has released that lens (7.2).

## 5.4 Cross-check

When a partition's Specialists finish and any of them raised a finding, each continues its own examination for one short, capped round, now seeing the others' findings — never their reasoning (DL-001). It may add a finding, sharpen one without lowering its severity, or suggest that one of its own is the same issue as another's. The round is a tunable rule (7.2).

## 5.5 Synthesizer

The Synthesizer receives the plan, the change's description and every finding, with the earlier ones on a re-review (8.1) — no code and no tools. It alone merges findings that are the same issue, and it writes the review's summary; it raises no findings of its own. A merged finding takes the highest severity among those merged and keeps each one's identity and lens. The Convener checks that no finding was dropped or softened before recording.

---

# Section 6: Context and Token Economics

A review is economical by construction, not by tuning: what each persona sees, and in what order, is designed around cost.

## 6.1 Shared inputs, separate reasoning

Personas that examine the same material receive it as the same opening — first the review's common inputs (the change's description, linked issues, repository rules, the plan), then a partition's material (its diff, orientation, the Scout's assessment and, on a re-review, the earlier findings there) — and only after that what is theirs alone: their charter and their task. A model provider reuses an identical opening across requests at a fraction of its first cost, so shared material is paid for in full once and cheaply by every persona after.

That is why openings run from most shared to least, why one model serves every persona in a review (reuse holds only within a model), and why each opening is prepared once before the personas that share it fan out. Everything beyond the opening — other files, history, the surface's records — is read through tools on demand, so a persona pays only for what it reads.

## 6.2 Spending where it matters

Work is spent only where it is needed: the Scout reads the whole diff only for a small change (5.2), Specialists run only where assigned (4.2), the cross-check only where there are findings (5.4), a re-review only on what moved unless it must widen (8.1), excluded hunks are never read (7.2), and the Synthesizer never reads code (5.5).

## 6.3 Budget

Each review runs under a budget of tokens and of time. Tokens scale with the size of the change, up to a cap the operator sets; time runs up to a limit the operator sets. A share of both is reserved for synthesis, and a review that exhausts either ends incomplete (4.6) and still publishes what it found.

---

# Section 7: Rules and Configuration

## 7.1 Settings and rules

- **Operator settings** — the budget's token cap and time limit, the model and its provider, the sandbox, how approval is enabled for each repository (7.4), who may converse with Panel, and where transcripts and history go. Only the operator sets them; nothing in a repository reaches them, and a change that edits them where they live in the repository, as a CI configuration does, is flagged (4.5).
- **Review rules** — what a review checks and how: lenses, exclusions, risk categories, the cross-check, requesting changes, and prose guidance for the personas.

## 7.2 Three layers of rules

- **Built in** — rules nobody can loosen: the invariants (Section 2) and a sandbox with no credential in it.
- **Operator** — every other rule, each marked mandatory or tunable. Built-in lenses are mandatory unless the operator releases them.
- **Repository** — may add guidance, Specialists where admitted (5.3), risk categories and exclusions, and may adjust what the operator left tunable. It never loosens a mandatory rule.

Exclusions reduce what is read, so every excluded hunk is listed in the artifact, whoever excluded it.

## 7.3 Where repository rules live

Both forms are read from the base revision (2.3): prose guidance in the repository's `REVIEW.md` files, which personas read as guidance, and a structured configuration for everything code acts on — added Specialists, exclusions, approval enablement, tunable rules. Nothing the Convener or the Gate acts on is read from prose.

## 7.4 Approval, blocking and requesting changes

Panel always reports, and comments where its surface allows. Acting on the verdict — approving, or failing a check that blocks merging — is off until enabled for a repository: by the operator alone, or by the repository's own configuration where the operator lets it decide. Where enabled, Panel approves a change that is approvable in either form and fails its check only on a blocked one, or on a run that failed (3.2), so the absence of a review never reads as approval. On needs a person or incomplete it does neither: withholding approval is what sends the change to a person.

Requesting changes on a blocked verdict is on by default and is a tunable rule. Panel withdraws its own request at the first review whose verdict is no longer blocked (4.4).

A repository its operator has not configured is a **guest**. There, by default, Panel states its verdict in the review — including that it would block — and acts on none of it, not even by requesting changes; the operator may set other guest defaults. A guest's repository rules apply as in any repository (7.2); being a guest changes only what Panel acts on.

---

# Section 8: Re-review, Reconciliation and Conversation

## 8.1 Re-review

When a change moves, or someone asks for another review, its next review reconciles the previous one, from what 3.4 says it may trust. The Convener locates earlier findings through both the index on the surface and Panel's own threads there: a thread Panel opened is a finding, or a risk the Scout raised (4.5), whether or not the index names it, and a finding's status is read only from its own thread (4.4). An open finding whose thread is gone stays open and gets a new one. Where a surface keeps no threads or index, the caller may hand Panel the previous artifact, which stands in for the surface's record and is trusted as far as its caller is. With no record Panel can trust, there is nothing to reconcile, and the review examines the whole change afresh.

Every open finding is re-checked against the change as it now stands by a Specialist of its lens — whether or not that lens has new work in this review — which receives the finding, its thread and the code, never the reasoning that raised it. Withdrawing a blocking finding may leave a smaller issue in its place, as an advisory linked to it. A problem Panel reported in an answer since is weighed the same way, and becomes a finding only if a Specialist confirms it. A finding whose lens has since been turned off stays open for a person to resolve. The plan's scope (4.2) — what is examined anew — is the change since the last reviewed revision, and any file no longer excluded: that revision is the head the surface itself records Panel's last complete review against, never one read from the index. It is the whole change when the surface records none, when the index is missing, when the merge base or the target moved, when the change's history was rewritten, when a lens was turned on since, or when the Scout judges that the new commits changed its shape.

An unmoved change — one standing as Panel's last complete review left it, with no lens turned on or exclusion lifted since — is the exception: nothing in it is examined anew, and that review's plan and the Scout's risks stand. An open finding is re-checked only when its thread has a reply Panel weighs, someone whose replies it weighs commented on the change itself, or the change's description or a linked issue was edited. With nothing to re-check, no persona runs. The review says that nothing was examined afresh, and why.

Specialists examining anew receive the earlier findings anchored in their partition, and those about the change as a whole, from every lens — with their status, never their reasoning — and raise none of them again except as 4.4 allows. The Scout receives the risks it raised earlier in the same way, and raises none that is settled except as 4.5 allows. The Synthesizer merges a new finding that is the same issue as an earlier open one into it, on its thread.

## 8.2 Conversation

The Scout reads each message. It answers a general question itself and hands a reply on a finding to a Specialist of that finding's lens, which receives the finding, its thread and the code. The Scout itself answers a reply on a risk it raised, from the risk, its thread, comments on the change itself, the code and the repository's documents. An answer may close a finding (4.4) or withdraw a risk (4.5). Each answer runs under its own budget and is published once (3.2).

---

# Section 9: Publication and Surfaces

## 9.1 What a review shows

The Herald publishes a review's summary, each finding and each risk the Scout raised on a thread of its own, and the actions the verdict calls for that are enabled for the repository (7.4). A finding anchored to lines or a file has its thread there; an advisory one about the change as a whole, left by a withdrawn finding, or that the surface cannot anchor, may be set out in the summary alone. Everything a review shows is rendered by code from its artifact.

## 9.2 Surfaces declare what they support

A surface adapter declares its capabilities — inline comments, threads, resolving, approving, requesting changes, checks, failure notices, keeping Panel's record (3.4). The Herald publishes what the surface supports, and the artifact holds everything. A terminal shows a review as a report.

## 9.3 Threads

A finding keeps one thread across the reviews of its change. When it closes as fixed or withdrawn, Panel resolves its own thread at the review where that closure counts (4.4). An accepted finding stays unresolved, so the accepted risk stays in view. Panel resolves a risk's thread when the risk no longer stands; while it stands, Panel reopens the thread if only the author resolved it. Panel resolves no thread it did not open.

---

# Section 10: Failure and Observability

## 10.1 Failure

A failure is reported as what it is (2.6); cancellation (4.1), shortfalls (4.6) and lost runs (3.4) are covered where they arise. Beyond those:

- A review that cannot be published is retried for a bounded time, then handed to the operator's store or to its caller, so it can be published later without being redone, while the change still stands (3.2).
- What Panel cannot read is never taken as absent: when the index, a thread, the repository's rules or the surface's record of the last review cannot be read, the review fails rather than proceeding as though there were none.
- A conversational answer that fails is replaced by a short notice that Panel could not answer and that asking again retries.

## 10.2 Observability

The artifact is the record of how a review ran (4.8). Full transcripts of each persona go to a sink only when the operator configures one; they contain the code under review, so they are off by default.
