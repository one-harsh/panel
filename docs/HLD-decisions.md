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
