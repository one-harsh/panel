# Panel — Decision Log

## DL-001: Personas share inputs, never reasoning (2026-12-07)

**Context.** A review examines one change through several lenses, and must stay economical.

**Options.** One context that applies every lens in turn; separate invocations that share reasoning (forwarded transcripts, a shared board of notes); separate invocations that share inputs only.

**Decision.** Separate invocations that share inputs only. Shared material reaches every persona as the same opening; reasoning never crosses. The Scout's assessment is passed on as a map and questions, never conclusions. The cross-check shares findings, not reasoning, and runs only where there are findings.

**Why.** Several lenses are worth more than one only while their mistakes are uncorrelated. Shared reasoning correlates them — most of all the Scout's, which sits upstream of every Specialist, so one wrong premise there would reach every lens. Separate invocations also run in parallel, finishing in the time of the slowest lens, and keep each context small, so every step stays cheap; one context applying every lens grows with each, and costs more per step.

**Costs.** Each Specialist orients itself in code others also read, reduced by orientation in the plan; an issue visible only by combining two lenses can slip between them, reduced by the cross-check; one model serves every persona, because shared openings are reused only within a model.

**Revisit if** measurement shows the cross-check rarely finds anything, or orientation dominates what Specialists spend.

## DL-002: Prior review state is an unsigned index (2026-12-07)

**Context.** A re-review reconciles the previous one, and Panel keeps no durable state of its own, so the previous review's state lives on the surface, where people with write access to the repository can edit it.

**Options.** Sign the state with a key the operator holds, ignoring it when the signature fails; keep it unsigned and let it only locate earlier findings.

**Decision.** An unsigned index. Whether a finding is still open comes from the surface's record of its thread — its resolution and the conversation on it — and from re-checking it, never from the index.

**Why.** Tampering with the index can only cause extra work — re-checks, a wider review, a repeated post. It cannot close a finding, because a finding's status is read only from the thread Panel opened for it, carrying its identity. It cannot hide one, because those threads are read whether or not the index names them. It cannot narrow a review, because the last reviewed revision comes from the surface's own record, and an index that is missing, or names a finding whose thread is gone, widens the review to the whole change — so an issue lost with its thread is raised again if it still holds. Those able to edit it can already change far more about the change than tampering grants. A key costs generation, storage and rotation in every deployment, and where reviews run in the change's own CI, the code under review can reach it.

**Costs.** An edited index can force a whole-change review, which is paid for in tokens. Someone who can both delete Panel's thread for a finding and remove it from the index makes it vanish from a narrowed re-review.

**Revisit if** anything comes to depend on the index's content rather than on what it locates — a closure, a severity, a verdict.

**Revised by:** DL-006

## DL-003: Panel's edges are programs of their own (2026-12-11)

**Context.** Panel meets the outside world at a few edges: code hosts, each needing its own adapter, client and credential, and multiplying across public, self-hosted and private hosts; and a sandbox, where the code under review runs and must hold nothing worth stealing.

**Options.** Build each edge into Panel; load it into Panel's own process at run time; run it as a program of its own that Panel starts and speaks to through a versioned protocol.

**Decision.** Programs of their own, each behind a versioned protocol and given only the authority its work needs. One that needs no outside authority, such as the terminal's adapter, may be built in. The model provider stays a seam inside Panel.

**Why.** It makes Panel open at its edges without changing Panel. Anyone can add a code host or a sandbox, in any language, and release it on its own schedule, without Panel being rebuilt or carrying that host's client. The rule that only adapters know a host is held by a process boundary rather than by review, and authority is held the same way: a host's credential reaches only its adapter, and a sandbox receives none. Loading an edge into Panel's own process would tie it to Panel's exact build and to the platforms that support it, and keep every credential within reach of everything else. The model provider differs: one wire protocol already reaches many providers, and a review's many calls to it, each reusing what earlier ones stored, are where its time goes, so a process boundary there costs most and gains least.

**Costs.** Each protocol is another public contract, versioned like the artifact, and breaking one breaks everything built on it. Panel starts, watches and times out extension processes, and treats one that fails or does not answer as a failure of what it asked. An operator installs extensions beside Panel. Each call crosses a process boundary, which costs little at the few calls a review makes to a host or a sandbox.

**Revisit if** an edge's needs cannot be met without breaking its protocol again and again; installing extensions proves a barrier that shipping them alongside Panel does not remove; or the model provider comes to need what only a process boundary gives, such as a credential the rest of Panel must not hold.

## DL-004: A refused claim counts only while its code stays unread (2026-12-17)

**Context.** A claim resting on code its Specialist did not read is refused, and the Specialist is told to read that code and record the finding again. Most do. Keeping every refusal as a shortfall made a review incomplete even when its Specialist read the code and recorded the same finding, or read it and saw nothing wrong.

**Options.** Keep every refused claim as a shortfall; keep none, treating a refusal as an error the Specialist answers, as a misquote is; keep one only while the code it cited stays unread; or have the Specialist answer each refused claim explicitly, recording it again or withdrawing it with a reason, before it may finish.

**Decision.** A refused claim counts as a shortfall only if, when its Specialist ends, some code it cited is still unread.

**Why.** Reading is what a refusal asks for, and it is mechanical to check. A claim backed by reading has become a finding or been judged groundless by the one persona whose judgement it was, and deciding what the findings are is a persona's work. A claim never backed by reading is a concern nobody checked, so it still keeps the review from being approvable, and a claim the material baited a Specialist into fails safe. Keeping none would let that unchecked concern pass; keeping all made a review fall short for doing what it was told; an explicit answer needs a claim's identity across attempts and more of the model's turns, for a distinction reading already draws.

**Costs.** A claim dropped after reading leaves only a log line, and one read for another reason and never recorded again is dropped the same way. A Specialist cut off before it reads still leaves the review incomplete, for a claim that may have been groundless.

**Revisit if** replays show Specialists dropping real problems after reading, or claims left unread when only an explicit answer would have settled them.

**Revised by:** DL-005

## DL-005: A Specialist may replace a refused claim, or retract its own finding (2026-12-20)

**Context.** A Specialist refused for citing unread code often records the same concern again on code it did read, leaving the code it first cited unread. Under DL-004 the refused claim still counts, so the review falls short although a finding a person reads carries the concern. Replays showed this alone turning reviews a person would accept, with advisories, into incomplete ones, and nearly every such claim was a true observation rather than one its Specialist would take back. A Specialist that found a finding it recorded wrong could only record another beside it, so both stood.

**Options.** Keep DL-004 as it stands; drop a refused claim once any finding stands where it pointed; let the Specialist name the refused claim a new finding replaces; also let it withdraw a refused claim whose code it never read; let it retract a finding it recorded, or only replace one.

**Decision.** A refused claim also stops counting when its Specialist records a finding naming it as what that finding replaces. A Specialist may also replace a finding it recorded, by naming it, or retract one, until it first finishes; a refused claim the retracted finding carried counts again. Nothing it declared is deleted: what no longer stands keeps a status saying why.

**Why.** Naming carries the concern into a finding, so nothing is lost, and only the Specialist knows which finding carries which claim: a match on where they point drops claims no finding carries. Withdrawing an unread claim drops a concern nobody checked, the case DL-004 keeps from being approvable, and it would most often happen where checking is no longer possible: a Specialist out of budget may still declare but no longer read, and material can bait a Specialist into a claim it then dismisses unread. A claim judged groundless on reading is already dropped under DL-004, so withdrawal would add only that unsafe case. Models in earlier testing also optimized towards finishing cleanly, taking back findings they had not been able to get to. Whether a Specialist may withdraw a refused claim stays open to implementation and tuning, measured against that habit. A recorded finding rests on code its Specialist read, so retracting it drops only a concern that was checked, and a claim it carried comes back rather than going with it.

**Costs.** Each refused claim carries an identity across attempts, which DL-004 avoided, and the model must name it; a Specialist that forgets leaves the review incomplete, which fails safe. A refused claim its Specialist could not read and would have taken back still keeps the review from being approvable. A finding retracted or replaced is kept whole in the artifact with its reason or its replacement, but not published, so a real problem a Specialist talks itself out of reaches a person only through the artifact.

**Revisit if** replays show findings naming refused claims they do not carry, or Specialists retracting real problems.

## DL-006: An index Panel alone can write carries each finding's record (2026-12-20)

**Context.** A re-review needs each earlier finding's lens, severity and members. Under DL-002 the index only locates, so these would come from published comments that anyone with write access can edit, letting an edit downgrade a blocker: the case DL-002 names as the reason to revisit it. Some surfaces offer a record only Panel's identity can write.

**Options.** Keep the index locating only and take the record from editable comments; have each re-check declare severity afresh; keep each finding's record in an index only Panel's identity can write, and treat a finding whose record lives elsewhere as lost.

**Decision.** The index may carry each finding's structural record — its id, lens, severity, members and anchor; a finding's status stays on its thread, the only place a closure counts. The record is trusted only where the surface keeps it in a record Panel's own identity alone can write, or in a previous artifact handed in by a caller that takes it only from Panel's own earlier run; anywhere else the index only locates, as DL-002 holds, and a finding whose record cannot be trusted is lost to reconciliation, so it is raised again if it still holds.

**Why.** Tampering still costs only extra work: an edited index widens the review and never closes, hides or softens a finding. Declaring severity afresh would let a finding's severity drift between reviews of unchanged code, the noise reconciliation exists to remove.

**Costs.** Surfaces without an identity-only record get no carried severity: their earlier findings are raised again rather than reconciled. A handed-in artifact keeps the bound only while its caller takes it from Panel's own earlier run; a caller that lets a change's author shape it lets a blocker be softened. A record has a size limit, and a finding it cannot hold is lost, which widens the review to the whole change.

**Revisit if** a surface needs carried findings without an identity-only record, or reviews regularly carry more findings than a record holds.
