# Questions and corner cases

What may surprise you once Panel is running. To set it up, start with [Configuration](configuration/README.md).

`/panel` comments work on GitHub only. On GitLab, [request a review from Panel's account](configuration/gitlab.md#start-a-review).

- [Starting a review](#starting-a-review)
- [Asking questions](#asking-questions)
- [Findings and risks](#findings-and-risks)
- [Time, cost and coverage](#time-cost-and-coverage)

## Starting a review

### I commented `/panel` and nothing happened

The App is only Panel's account. [The workflow](configuration/github.md#run-it-in-github-actions) runs Panel, and it must be on the default branch. You must also be someone [who can start a review](configuration/github.md#start-a-review).

### What is the difference between `/panel` and `/panel review this please`?

`/panel` starts a review, and cancels one that is already running. With words after it on the same line, Panel answers them first. It then reviews only [if they call for it](configuration/github.md#ask-a-question), and cancels nothing.

### Should I comment `/panel` while a review is running?

Usually not. The running review already covers that commit, and a push starts a new one. What a cancelled review has used is still paid for.

### I made the workflow's `review` job a required check. Why does `/panel` not turn it green?

GitHub does not attach a run that a comment started to the pull request. Rerun the failed or cancelled job from the Actions page instead.

### Why did Panel post two reviews of the same commit?

Two were running at once, for example after two questions. The one that finishes second normally starts again from the first, so it is short and repeats nothing. What it had done before that is still paid for. If both finish within seconds of each other, both can be posted in full.

### I pushed, but the old review kept running

On GitHub, a push cancels a running review unless a question started it. On GitLab, a push cancels none. An outdated review posts nothing.

## Asking questions

### Why did the first review ignore my comment?

A change's first review does not read the conversation. Put what it should know in the description, or ask for another review once the first is posted.

### Why did my question start a review?

Panel took it as a request for one, or as an argument against an open finding or a risk, or it found a new problem while answering. Only a review can change the verdict. Panel can misjudge this, and the review is then paid for.

### Can I ask several questions at once?

Yes, but the answers do not see each other, and nothing limits how many you can ask. One comment with all your points gets one answer and at most one review.

### The answer calls a finding open, but I resolved it

An answer goes by the last review as it was posted. The next review counts what has been settled since.

## Findings and risks

### Would a second review find the same things?

Not exactly, because a model does the examining. So when nothing was pushed, Panel does not examine the change again. It only checks what is still open against what people have said since.

### Why did a finding I had settled come back?

The code it rests on changed, or new code brought the problem back. Panel can also fail to recognize an old finding in new words, and raise it again.

The opposite can happen too: new code brings a withdrawn problem back, and Panel takes it for the old finding. The review then says that the old finding was found again, and leaves it closed.

### I explained why a risk is fine. Why is it still there?

It depends on who raised it:

- **A rule did,** such as one for files that take payments. It stands for as long as the change does what the rule names, whatever anyone says. A person approves the change instead.
- **Panel did.** It goes when Panel finds in the code or the repository's documents that you are right, or when someone other than the change's author resolves its thread.

### Why does Panel write "Still holds" at every review?

Someone resolved the thread of their own change while the finding still held, and Panel may not reopen threads there. [Its App needs *Contents: write*](configuration/github.md#what-you-can-get) for that.

## Time, cost and coverage

### Why is a review incomplete when the last one was not?

It ran out of [its time or tokens](configuration/settings.md#the-budget). A slow model provider alone can cause that. The review says what it did not examine.

### Why did Panel leave out a file I added?

Its name matches an `exclude` rule, which leaves files out unread. The review lists each one. A [`never_skip` rule](configuration/settings.md#rules-for-every-repository) keeps a file in.

### A review says that a model request failed, but little about why

The provider's message can hold details that are not for everyone who reads the change. Panel writes it to its log, which whoever runs Panel can read.

### Who can see what a review cost?

Everyone who can read the review. Each one ends with its cost and its use of tokens.
