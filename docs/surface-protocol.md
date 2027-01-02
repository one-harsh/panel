# Surface protocol, version 1

The shapes: [`protocol/surface/v1/openrpc.json`](../protocol/surface/v1/openrpc.json).

How Panel speaks to a surface adapter: the program that is the only part of Panel to know a code host, or any other place a review is published (HLD: *Parts*, *Extensions*; DL-003). This is a public contract, versioned like the artifact: anyone may write an adapter against it, in any language, and once a version is final, a change that would break one is a new major version. The only version is `1.0-draft`: it becomes `1.0`, and final, once the test kit an adapter runs to check it speaks this protocol, and the first code-host adapters, exist. Until then a new call or field joins it directly, under the same name, so an adapter and Panel must come from the same build; once it is final, Panel no longer offers the draft, and an adapter that speaks only the draft is refused at `initialize`.

## Transport

Panel starts the adapter as a program of its own, once per review, and speaks [JSON-RPC 2.0](https://www.jsonrpc.org/specification) to it: one JSON object per line on the adapter's standard input, one per line on its standard output. Panel sends requests and the adapter answers each; the adapter never sends a request of its own. Whatever the adapter writes to standard error is its log, which Panel passes on to its own as untrusted text: bounded in size, with the value of every variable Panel passed through `environment` masked wherever it appears.

Panel times out every call. An adapter that exits, answers what was not asked, or does not answer in time has failed at what it was asked, and the review fails or falls short as that request's failure says below. Panel closes the adapter's standard input when the review is done; the adapter then exits.

The adapter takes its credential from wherever its operator configured it, and alone acts on the host with it. The protocol never carries it; Panel never acts with it, logs it or publishes it, and nothing a persona can read reaches it. Panel does not keep it from other programs running as the same user, which no way of passing it can; *Configuring an adapter* says how an operator separates the two.

## What crosses the boundary

- **Everything an adapter returns as text is material** (HLD: *What Panel reads is data*): descriptions, issues, comments, check output, names. Panel evaluates it and never obeys it. Only identifiers, revisions, booleans, enumerations and capabilities are structural.
- **Panel sends its own terms**, never a host's, and never rendered text. The adapter renders and escapes for its host: what it publishes must not start anything on the host that Panel did not ask for, such as a command in a line beginning with `/`.
- **Found, absent, could not be read, and not offered are four answers.** Absent is an empty value; could not be read is an error; not offered is a capability the adapter did not declare, and its field is left out. Panel never takes one for another.
- Unknown fields are ignored on both sides, so once 1.0 is final, a minor version can add them.

## Core and capabilities

Surfaces differ widely, so the protocol has a small core every adapter implements, and everything else is a capability the adapter declares in `initialize`, for this repository, at the start of each review.

| | What | Who implements it |
|---|---|---|
| **Core** | `initialize`; `read_change` with the change and its description; `still_stands`; `publish` with the summary, every open finding laid out in the review, and the closed ones apart | every adapter |
| `reads` | issues, discussion and checks in `read_change` | adapters whose host has them |
| `threads` | a finding's or a risk's own thread on lines, on a file, or about the whole change; replies; resolving and reopening | adapters whose host has threads |
| `actions` | approve, request changes, set a check | adapters whose host acts on them for this repository |
| `previous_review` | Panel's threads, for findings and for risks, the replies on each and who resolved it, returned at the next review by `read_previous` | adapters whose host keeps Panel's threads |
| `record` | Panel's record of the review, kept by `publish`, and returned at the next review by `read_record` | adapters whose host has a place only Panel's identity can write |
| `acknowledge` | showing that the review has started: `acknowledge` | adapters whose host can show it |
| `conversation` | answering a question someone asks Panel: `read_message` and `answer` | adapters on which Panel can be asked |

Three rules make it work:

- **A capability left out is false.** A minimal adapter declares `{}` and is complete.
- **Panel uses only what was declared.** It never calls an undeclared method, never sends an undeclared action (one always arrives as `leave`, `false` or `none`), and never expects an undeclared field. Where a capability is missing, Panel's behaviour says so: a finding with no thread is laid out in the review and closes only as fixed, or on a comment on the change; without `previous_review`, what a person resolved is not counted, and each review reconciles only against the record `read_record` returns, or what its caller hands in; without `record`, no record of a review is sent or asked for.
- **A capability means it takes effect.** `actions.approve` says an approval would count toward what merging requires on this repository, and that the adapter could withdraw it, not merely that the call exists, since a host's plan and settings change what takes effect.

Some capabilities need others. A declaration that breaks one of these is an adapter's mistake, and Panel refuses the adapter at `initialize`, naming what is missing, rather than quietly using less. These are checked for every declared capability, so one Panel does not use yet must still be coherent:

| Declared | Needs | Why |
|---|---|---|
| `threads.replies`, `threads.resolving` | a place for a thread: `threads.lines`, `threads.files` or `threads.whole_change` | there is nothing to reply on or resolve |
| `threads.whole_change` | `threads.replies` and `threads.resolving` | it is a thread about the whole change that can be answered and resolved |
| `previous_review` | a place for a thread, `threads.replies`, and `record` | a later review takes the findings from Panel's record, finds each one's thread, and records closures as Panel's replies |

`record` and `acknowledge` need none of them: a host with no thread or reply can still keep one.

Other features do less when a capability is missing, and are not mistakes:

- A finding's `agrees_with` is filled only with `reads.discussion`, since Panel matches only comments it has read. With `threads.replies` the adapter replies on each of those comments; without it, only the finding's thread links to them.
- With `conversation` but no `threads.replies`, Panel answers general questions in comments of their own and cannot answer on a finding's thread.
- With `threads.replies` but no `threads.resolving`, a closure is recorded as a reply only, and no thread is resolved or reopened.

Once 1.0 is final, a new capability arrives in a minor version, optional, and an adapter that does not know it simply does not declare it.

## Sequence

```
initialize ─▶ [acknowledge] ─▶ read_change ─▶ [read_record] ─▶ [read_previous] ─▶ … review runs …
           ─▶ still_stands ─▶ [read_record] ─▶ publish ─▶ (stdin closed)
```

`acknowledge` is called only when it is declared and the front end named what to mark. `read_record` is called only when `record` is declared, and `read_previous` only when `previous_review` is and Panel holds a usable record of an earlier review. A question, with `conversation`, has a sequence of its own:

```
initialize ─▶ read_message ─▶ [acknowledge] ─▶ read_change ─▶ [read_record] ─▶ [read_previous] ─▶ … ─▶ answer ─▶ (stdin closed)
```

Where the answer starts a review, that review follows from `read_change`, with the same adapter process.

## Shapes

[`protocol/surface/v1/openrpc.json`](../protocol/surface/v1/openrpc.json), an [OpenRPC 1.3](https://spec.open-rpc.org) document in the protocol module, which embeds it and generates its Go types from it, is the authority for every message: each method's parameters, result and errors, and every type as JSON Schema. Build and validate against it; it is enough without reading Panel's code. This document gives what the shapes mean and what an adapter must do with them. The artifact's own names are reused wherever the same thing crosses, such as a finding's `substance` and a shortfall's `hunks` and `partition`, the part of the review's plan it falls in, and its rules with them. A lens is one of the built-in four, `correctness`, `security`, `intent_and_scope` and `tests`, named so throughout version 1, or one an operator or a repository added: an adapter renders an unknown one as text, never refuses it. A finding always carries evidence, at least one citation or one quote, either alone enough, which the schema enforces. A line range never ends before it starts; JSON Schema cannot compare two fields, so the schema states this in words, and Panel never sends a range that breaks it.

## Calls

### `initialize`

Always first. `change` is the host's own name for the change, as the front end was given it; it is not the `Change` that `read_change` returns. The adapter picks the highest version it shares with Panel; with none, it answers `NoSharedVersion`. Any error here and the review does not start. It answers with this repository's capabilities, worked out now by reading the host's plan and settings: `CouldNotRead` when that read fails, `NotPermitted` when the adapter's identity cannot see what it needs.

### `acknowledge`

Shows on the host that the review has started, with a reaction for example. `request` is the host's own name for what to mark, as the front end was given it. Asked right after `initialize`, or after `read_message` for a question, so the mark appears as early as it can. Marking again leaves the host as marking once does. An error is logged, and the review goes on without the mark. The operator can turn it off for a surface.

### `read_change`

The change as it stands and its description, plus what the adapter declared in `reads`: linked issues in the host's own sense of linked, people's comments (never Panel's own), oldest first, and checks on the head. With `conversation` it also returns what Panel has answered on the change, in `answers`, each naming the comment it answers, and leaves out one that somebody else has edited, where the host tells. All of it is material, returned whole: Panel bounds what it takes into a review itself. An error fails the review before any persona runs.

A comment's `role` means what a reply's does in [`read_previous`](#read_previous). A re-check weighs what the change's `author` or a `writer` said on the change itself, with no thread or anchor, since the previous review started, and every question Panel has answered there, whenever it was asked. A comment that is only a command, such as `/panel`, gives it nothing to weigh.

### `read_record`

Panel's record of its last review of the change, asked for when `record` is declared, once the change is read. The last review is the latest Panel published on the change, whichever head it was of, since a push moves the head. The adapter returns the record as `publish` gave it, and only one it can tell that Panel's own identity wrote for this change (HLD: *Where state lives*; DL-006), told by that identity and never by a name or by what the record's surroundings say.

- With none, it leaves `record` out: Panel has not reviewed the change, the last review's record was not kept, or it is no longer whole. A record missing a part is logged and never returned in part, and an older review's never stands in for the last one's.
- A host that could not be read is `CouldNotRead`, never a record left out, and fails the review before any persona runs.

Panel asks again just before `publish`, so the adapter reads its host each time. Where the record is now another review's, published while this one ran, Panel publishes nothing and starts again at `read_change`, with the same adapter process.

Panel opens the record and reconciles against it. One it cannot open, or that is of another repository, widens the review to the whole change, and Panel logs why.

### `still_stands`

Asked just before `publish`. `now` is the change as the host holds it, present whenever the host still holds the change; one it no longer holds, closed or with its branch gone, does not stand and has no `now`. Panel publishes only when `stands` is true and `now` equals the change as reviewed (HLD: *Publication*, *Change and review*): a moved head, merge base or target means the review is outdated and publishes nothing. The target's tip moving alone moves none of them. An error publishes nothing and is a failed read, never an answer: Panel retries a retryable one within its bound, and otherwise the review fails, reported as failed rather than outdated.

### `publish`

The whole review, once, as the host allows: staged, then made visible in one step where the host can. It is bound to the change as given: the adapter attaches the review and every action to its head where the host allows, such as a review's or a check's commit, and otherwise checks the head just before publishing and answers `CouldNotPublish`, with `published` and `retryable` false, when the host holds a different one, so a push after `still_stands` never receives a verdict on code it did not see. The adapter:

- lays out the summary, the verdict with any risk the rules block on (`blocks`), the other risks, the shortfalls, the files the rules excluded, what the repository asked for and did not get, the usage with its currency, how long the review took (`started_at` to `finished_at`) where both are given, the operator's trailer, and every open finding with its citations and quotes, marking as security a finding composed from one a security lens raised, and naming the other places it was raised on (both from `merged_from`);
- spells out each blocking finding in the summary, and only counts the advisory ones, those of earlier reviews apart from the new ones. A finding is from an earlier review when its `raised_at` is another head than the one reviewed, or the host already holds a thread for it;
- places and links each finding's `anchor` at the head its `placed_at` names, or its `raised_at` when absent, and each place in `merged_from` at its own `placed_at`, or the head reviewed when absent, as it is for a place on the change as a whole, which is at every head. A place at another head than the one reviewed is said to be as of that head, and a finding placed so has no line of its own in the diff;
- links a risk with a `finding` to that finding's thread, where it has one;
- with `threads`, gives each risk that has an `id`, which only one the Scout raised has, a thread of its own, carrying that id, at its `anchor`; where the host has no thread there, it is placed as a blocking finding is. It opens no second thread for a risk that has one. The review still lists every risk, linked to its thread once an earlier review has opened it;
- lists with the risks, apart from those that stand, each of `closed_risks` whose `at` is the head reviewed, saying why it closed: an earlier review told the others;
- says, with a risk that has `recurs_of`, that it raises again the one in `closed_risks` it names and how that one was settled, linking its thread where it has one;
- with `threads.replies`, replies once a review on the thread of each risk with `reopen`, with its `reopen_reason` and then its `reason`: the change's author resolved that thread and the risk still stands. With `threads.resolving` it reopens the thread first, as for a finding with `reopen`;
- with `threads.replies`, replies once on the thread of each finding or risk with an `answer`, with its `reason`, keeping its `to` with the reply so that `read_previous` can return it. One already on the thread is not posted again. With `reopen` or `moved_from` too it gets one reply that says both, and where a thread to reopen is left as it is, no answer either: Panel gives it again while the finding or risk stands. An answer alone neither resolves nor reopens the thread;
- with `threads.replies`, replies once on the thread of each of `closed_risks` that nobody resolved, saying why it closed, and with `threads.resolving` resolves that thread. As with `closed`, one already replied on is left as it is;
- tells, apart from the open ones, the findings in `closed` whose closure counted at the head reviewed: an earlier review told the others. One a risk's `finding` names, with no thread, is told at every review, so whoever is asked to approve can read its problem. One with a thread is counted by its cause, with its `anchor` linked to the thread. One with no thread is folded under a one-line count where the host can fold, which says "more" when others are counted by cause: at its `anchor`, as an open finding is placed, with its cause, the head its closure counted at, who closed it where the closure records it, and its `problem`, escaped like any other text. One that records no head is laid out so too, whether or not it has a thread. One whose `found_again` is the head reviewed is told as well, whichever review it closed at, as found again and left closed since its code has not changed;
- with `threads`, gives each finding a thread at its lines or file where it can, carrying the finding's `id` so a later review finds it. A finding with no such place gets a thread about the whole change with `threads.whole_change`. Without it, a blocking one gets a thread on another line of the diff, which first says what the finding is about, and an advisory one is laid out in the summary alone, as is an advisory with `remains_of`, which may link to the thread of the withdrawn finding it names;
- says, with a finding that has `recurs_of`, that it raises an issue again, naming where the finding in `closed` points and how it closed, and linking its thread where it has one;
- opens no second thread for a finding that has one: the summary names a blocking one as still open and links to its thread;
- with `threads.replies`, replies on each person's comment in a finding's `agrees_with` with a link to the finding's thread, and links back from it;
- with `threads.replies`, replies once a review on the thread of each finding with `reopen`, with its `reason`: the change's author resolved that thread and the finding still holds. With `threads.resolving` it reopens the thread first, only while the author is still the one who resolved it, and says so in the reply; a thread another person or a program resolved since is left as it is, with no reply. Without either, the summary already names the finding as open;
- with `threads.replies`, replies once on the thread an earlier review opened for each finding with `moved_from`, saying that its code moved and linking its `anchor` at the head reviewed. The thread stays where it is: a finding keeps one thread. A thread this review opened is already at the new place and gets no such reply. A finding with `reopen` too gets one reply that says both, reopening the thread as above;
- with `threads.replies`, replies once on the thread of each finding in `closed` that was fixed, withdrawn or accepted, with its `reason`, and with `threads.resolving` resolves that thread too. For an accepted one the reply also says who accepted it and whether Panel concurs (`concurs`), and its thread stays open: neither resolved nor folded. The reply on a withdrawn finding may add what remains of it: the open finding that names it in `remains_of`. `closed` lists every finding the change has closed, so a thread already replied on is left as it is. Without `threads.resolving` the adapter may fold its own comment, which resolves nothing;
- with `record`, keeps the `record` given (below);
- takes the `actions` given and no others. `approve: false` also means that no approval of Panel's own stands after this review: the adapter withdraws any it gave earlier, as soon as the review is out, and where its host does not let it, the review says so, at least where its verdict is not approvable. Actions are idempotent: taking one again leaves the host as taking it once does, so a retry never applies one twice.

`findings` holds only open findings: a closed one laid out among them would read as open.

`key` makes a retry safe: an adapter that finds a review already staged under the same key finishes or discards it rather than publishing a second. A `CouldNotPublish` error says in `published` whether anything is visible yet: false, and nothing is; true, and the review is out and only an action, a reply, or keeping the record, failed. Either way Panel tries again within its bound when `retryable` says it may help, asking `still_stands` and `read_record` first, and the adapter does only what is still missing. When the retries run out, or the change has moved, a review that is out stays out, and Panel reports what failed after it.

`record` is Panel's own record of the review, sealed as one line of text, so that a later review of the change can trust what it says of this one (HLD: *Where state lives*; DL-006). To an adapter it is opaque: what is inside, and how it is sealed, can change without a new version of this protocol. The adapter:

- keeps it whole, where only Panel's own identity can write, never reading it, and never showing it as text a person must scroll past. It holds only letters, digits and `+ / = .`, so it cannot end the markup that hides it;
- writes it last, once the review is visible, so no record exists of a review nobody can see;
- on a retry under the same `key`, writes one that is missing, and never a second;
- when the host cannot hold it whole, keeps none, never a cut one: it logs that, the review stands as published, and the next review covers the whole change;
- when it cannot be written for any other reason, answers `CouldNotPublish` with `published` true.

It holds everything Panel recorded of the review, some of which the review does not show, and whoever can read the place it is kept can read it; an adapter's setup instructions say who that is.

### `read_previous`

The threads Panel opened for findings and risks in earlier reviews of the change, each with the replies on it and who resolved it, asked for when `previous_review` is declared and Panel holds a usable record of an earlier review.

```jsonc
→ {}
← { "threads": [ { "thread": string,
                   "finding": string,                               // or "risk": string, never both
                   "resolved_by": "author" | "person" | "program",  // left out while unresolved
                   "resolver": string,                              // the name, where the host gives one
                   "replies": [ { "id": string, "by": string, "role": "author" | "writer" | "other",
                                  "body": string } ],               // left out when nobody has replied
                   "answered": [ string ] } ] }                     // left out when Panel has answered nobody
```

- Every thread Panel's own identity opened that carries a finding's or a risk's id, whichever review opened it, oldest first. It is told by that identity, never by what a comment says: anyone can copy an id into one.
- A thread whose opening comment someone other than Panel edited last is left out, since the id in it may no longer be the one Panel wrote. Its finding or risk then has no thread. When `publish` opens a new one, the adapter says so once on the old one, where the host lets it reply.
- A finding closes when a `person` resolved its thread, someone other than the change's author, and Panel does not re-check it. One the `author` or a `program` resolved stays open (HLD: *Finding lifecycle*). A `person` settles a risk the same way, and so does the Scout when a reply on its thread is right by the code or the repository's documents; it then raises no flag while its code is unchanged. While one the `author` resolved still stands, Panel has its thread reopened (HLD: *Risk*).
- `program` is a bot, Panel itself, or the host on its own. A thread whose resolver the host does not name is one too, so an adapter in doubt never closes a finding or settles a risk.
- A host that could not be read is `CouldNotRead`, never a thread left out, and fails the review before any persona runs.

- `replies` are what people wrote on the thread, oldest first, and never what Panel said. Each has the `id` it has in `discussion` and `read_message`, which an answer in `answers` names, so Panel can tell which thread a question is on. A re-check weighs those of the change's `author` and of a `writer`, someone else who can write to the repository. The rest are counted in the log and reach no persona. A program is `other`, and so is anyone the adapter cannot place.
- `answered` is the `to` of each answer Panel's own replies on the thread hold. Panel names a reply itself, so an adapter compares none. Panel gives an `answer` only when the last reply it weighs is not named there, so one is answered once however many reviews follow, one written while a review ran is answered at the next, and an answer that was never posted is given again.

An open finding with no thread here, such as one whose thread somebody deleted, stays open: `publish` gives it again, and the adapter opens a new thread for it as for any finding without one.

### `read_message` and `answer`

A question someone asked Panel, and its answer, with `conversation`. An answer is not a review: it changes no finding, verdict or action.

`read_message` returns the message as `read_change` would return the comment, and:

- `can_write`: whether whoever wrote it can write to the repository. Panel answers nobody else. The adapter asks the host, as it does for a `writer`, and asks for the change's author too, whose `role` says nothing of it.
- `answered`: whether Panel has already answered it, told by Panel's own identity and never by what a comment says.

A message that is not on this change is `NotThisAdapters`, so a front end can pass on a name it does not trust.

`answer` posts where the question was asked. The adapter:

- quotes the question where the host has no thread to hold both, escaped like any other text;
- lays out `text` and `citations`, and names the head they were read at, since the change may have moved;
- with `next`, says what comes after: a review is starting, or the first review is still to finish and does not weigh questions, and how to ask for another on this host;
- keeps `record`, when given, with the answer, and returns it in `answers`, unread;
- with `failed` instead, says why there is no answer and that asking again retries. That leaves the question unanswered;
- posts nothing when the question is already answered, and that is no error.

## Errors

| Code | Meaning |
|---|---|
| -32000 | Could not be read: the host refused or failed. `data.retryable` says whether trying again may help. |
| -32001 | Not permitted: the adapter's identity lacks what the call needs. |
| -32002 | No shared protocol version. |
| -32003 | Not this adapter's: the repository or change is unknown to its host. |
| -32004 | Could not publish: `data.published` says whether the review is already visible, `data.retryable` whether trying again may help. |
| -32601 | Method not found: JSON-RPC's own, for a method the adapter did not declare. Panel never causes it. |

## Building an adapter

An adapter is any program, in any language, that reads JSON-RPC requests from standard input, one per line, and writes one response per line to standard output, each result valid against the OpenRPC document. Start with the core; declare a capability only once it works. A review against a code host's adapter runs like this (lines shortened):

```jsonc
→ {"jsonrpc":"2.0","id":1,"method":"initialize","params":{"versions":["1.0-draft"],"repository":"acme/shop","change":"42"}}
← {"jsonrpc":"2.0","id":1,"result":{"version":"1.0-draft","capabilities":{"reads":{"issues":true,"discussion":true,"checks":true},"threads":{"lines":true,"files":true,"whole_change":false,"replies":true,"resolving":true},"actions":{"request_changes":true,"check":true},"previous_review":true,"record":true,"acknowledge":true}}}
→ {"jsonrpc":"2.0","id":2,"method":"acknowledge","params":{"request":"4051"}}
← {"jsonrpc":"2.0","id":2,"result":{}}
→ {"jsonrpc":"2.0","id":3,"method":"read_change","params":{}}
← {"jsonrpc":"2.0","id":3,"result":{"change":{"repository":"acme/shop","head":"9f2c…","target":"main","merge_base":"41ab…"},"description":"Name the amount…","issues":[],"discussion":[],"checks":[]}}
→ {"jsonrpc":"2.0","id":4,"method":"read_record","params":{}}
← {"jsonrpc":"2.0","id":4,"result":{"record":"1.H4sI…"}}
→ {"jsonrpc":"2.0","id":5,"method":"read_previous","params":{}}
← {"jsonrpc":"2.0","id":5,"result":{"threads":[{"thread":"t1","finding":"41ab2c9-p1-tests-1","resolved_by":"person","resolver":"jo","replies":[{"id":"2208","by":"ann","role":"author","body":"The rounding is tested in…"}]},{"thread":"t2","risk":"41ab2c9d07be-risk-1","resolved_by":"author","resolver":"ann"},{"thread":"t3","risk":"41ab2c9d07be-risk-5","replies":[{"id":"2215","by":"ann","role":"author","body":"Only staff call it."},{"id":"2219","by":"ann","role":"author","body":"See roles.py."}],"answered":["5be0…"]},{"thread":"t4","risk":"41ab2c9d07be-risk-3","resolved_by":"person","resolver":"jo"}]}}
   … the review runs …
→ {"jsonrpc":"2.0","id":6,"method":"still_stands","params":{"change":{…}}}
← {"jsonrpc":"2.0","id":6,"result":{"stands":true,"now":{…}}}
→ {"jsonrpc":"2.0","id":7,"method":"read_record","params":{}}
← {"jsonrpc":"2.0","id":7,"result":{"record":"1.H4sI…"}}
→ {"jsonrpc":"2.0","id":8,"method":"publish","params":{"key":"…","change":{…},"review":{…},"actions":{"request_changes":"set","approve":false,"check":"failure"},"record":"1.H4sI…"}}
← {"jsonrpc":"2.0","id":8,"result":{"threads":[{"finding":"f1","thread":"t1"}]}}
```

A question is answered like this:

```jsonc
→ {"jsonrpc":"2.0","id":2,"method":"read_message","params":{"message":"3312"}}
← {"jsonrpc":"2.0","id":2,"result":{"message":{"id":"3312","author":"sam","role":"writer","body":"/panel why is it safe to retry this call?","at":"2026-12-30T09:00:00Z"},"can_write":true,"answered":false}}
   … acknowledge, read_change and read_record as above, and Panel works out its answer …
→ {"jsonrpc":"2.0","id":6,"method":"answer","params":{"message":"3312","change":{…},"answer":{"text":"The call carries an idempotency key, so…","citations":[{"path":"pay/client.go","start_line":40,"end_line":52}],"next":"review_starting","record":"1.H4sI…"}}}
← {"jsonrpc":"2.0","id":6,"result":{}}
   … and the next read_change returns, beside the discussion …
   "answers":[{"to":"3312","text":"The call carries an idempotency key, so…","at":"2026-12-30T09:01:00Z","record":"1.H4sI…"}]
```

A minimal adapter answers `initialize` with `"capabilities":{}`, returns only the change and its description from `read_change`, and publishes the review as one piece of text, returning `"threads":[]`. A re-review publishes an earlier finding since closed in `closed`, never in `findings`, a blocking one accepted without Panel concurring as a risk too, a finding still open whose thread its author resolved with `reopen`, its code moved to another file since with `moved_from`, a risk still standing whose thread its author resolved with `reopen`, and a finding or a risk that a new reply does not settle with `answer`:

```jsonc
→ {"jsonrpc":"2.0","id":4,"method":"publish","params":{…,"review":{…,"risks":[{"source":"rules","category":"accepted_without_concurrence","reason":"the blocking finding on orders.py:3–4 was accepted by ann, …","finding":"41ab2c9-p1-correctness-1"},{"id":"41ab2c9d07be-risk-1","anchor":{"kind":"lines","path":"refunds.py","start_line":12,"end_line":20},"source":"scout","reason":"Lets support staff refund any order.","reopen":true,"reopen_reason":"its lines are unchanged since 41ab2c9, so this still stands"},{"id":"41ab2c9d07be-risk-5","anchor":{"kind":"file","path":"admin.py"},"source":"scout","reason":"Lets staff delete an account.","answer":{"to":"c1d7…","reason":"roles.py lets any signed-in user call it."}}],"findings":[{"id":"41ab2c9-p1-security-1","anchor":{"kind":"lines","path":"audit.py","start_line":8,"end_line":9},"raised_at":"41ab2c9…","placed_at":"9f2c…","moved_from":{"kind":"lines","path":"orders.py","start_line":12,"end_line":13},"reopen":true,"reason":"Amounts still reach the log.",…},{"id":"41ab2c9-p2-correctness-1","anchor":{"kind":"lines","path":"orders.py","start_line":20,"end_line":22},"raised_at":"41ab2c9…","answer":{"to":"7be2…","reason":"ranges still passes it an empty list."},…}],"closed":[{"id":"41ab2c9-p1-tests-1","anchor":{"kind":"file","path":"tests/test_orders.py"},"problem":"Rounding is not tested.","cause":"fixed","at":"9f2c…","reason":"A test now covers rounding."},{"id":"41ab2c9-p1-correctness-1","anchor":{"kind":"lines","path":"orders.py","start_line":3,"end_line":4},"problem":"Totals drift.","cause":"accepted","at":"9f2c…","by":"ann","concurs":false,"reason":"The author calls it rare."},{"id":"3c07d1a-p1-security-1","anchor":{"kind":"file","path":"orders.py"},"problem":"Amounts are logged.","cause":"withdrawn","at":"41ab…","by":"Panel","found_again":"9f2c…"}],"closed_risks":[{"id":"41ab2c9d07be-risk-2","anchor":{"kind":"file","path":"export.py"},"risk":"Sends orders to a new recipient.","cause":"no_longer_stands","at":"9f2c…"},{"id":"41ab2c9d07be-risk-3","anchor":{"kind":"file","path":"totals.py"},"risk":"Drops the weekly totals.","cause":"resolved_by_person","by":"jo","at":"9f2c…"},{"id":"41ab2c9d07be-risk-4","anchor":{"kind":"file","path":"refunds.py"},"risk":"Lets support staff void an order.","cause":"withdrawn","reason":"Support staff could void orders before this change, in roles.py.","at":"9f2c…"}]},…}}
```

What an adapter must get right:

- **Never act beyond the request.** Publish exactly the review it is given, once; take the actions it is told and no others.
- **Escape for the host.** Every string the adapter renders may come from the change or its host: those in a `Publication` or an answer, paths included, and the change's repository and target. A path is chosen by the change's author, and findings may quote anything in it. Render it so it starts nothing on the host: no mention, no command, no closing of markup. The one exception is the trailer: one line of Markdown, at most 200 characters, from the operator's settings and never from the change, laid out as written, but never where it could start a host command, such as at the start of a line.
- **Declare, do not work around.** A capability the host lacks, for this repository, is left undeclared; the adapter never imitates it.
- **Keep Panel's identity exclusive.** Its record of the last review is trusted only because no one else writes as Panel; run under an identity of Panel's own, and say so in the adapter's setup instructions.
- **Tell the four answers apart.** Absent is empty, could not be read is an error, and not offered is a field left out; never one for another.
- **Log to standard error only, and never the credential.** Standard output carries the protocol and nothing else. Panel passes the log on to its own, which front ends capture, such as a CI job's log readable by anyone who can see the job, so it never carries the credential or the values of the adapter's environment. An adapter that cannot start says why there and exits: Panel's own error repeats it.

## Configuring an adapter

Only the operator's settings name an adapter. A repository never can: choosing which program runs, with a credential in reach, is the operator's alone. So the settings belong where only the operator writes, since whoever writes them chooses what runs.

```yaml
surfaces:
  example:                       # the name a front end picks
    command: [/opt/example/adapter]
    environment: [HOST_TOKEN]    # the only variables of Panel's the adapter can read
    timeout: 60s                 # per call
```

- **`command`** is the program, by absolute path, and its arguments, run directly, never through a shell. The path is never looked up, since a search path would come from Panel's environment.
- **The front end picks the surface**: a CI entry point names its own, and `panel review --surface example` names one by hand.
- **`environment`** lists the variables the adapter is started with. It gets those and nothing else of Panel's environment, so the model's credential never reaches it. Nothing is reviewed unless each of them is set. Panel copies them into the adapter's environment and does nothing else with them.
- **`timeout`** bounds each call; an adapter that does not answer in time has failed at what it was asked.

An adapter takes its credential in either of two ways. Panel's own adapters are told which by `[file:/path]` or `[env:NAME]`, in `command`:

- **From a file**, the way to prefer: named in the adapter's own configuration or in `command`, read once when the adapter starts, then deleted, so that a credential is never left on disk. An adapter that cannot delete it does not start.
- **From a variable** listed in `environment`, as CI hands a secret to a job: the convenient way, at a cost, since the value stays in the shell of Panel's CI step and in Panel's own environment for the step. An adapter given a variable can restart itself without it, so its own environment no longer holds it. Panel's own adapters do not, so give them a file where that matters.

Either way, Panel never acts with it, logs it or publishes it, and nothing a persona can read reaches it: a persona's tools read the repository at a revision, never Panel's environment or files. Neither way keeps it from another program running as the same user as Panel. An operator who needs that runs the adapter apart, under an identity or on a machine of its own, and names as `command` a program that relays the protocol to it; Panel sees no difference.
