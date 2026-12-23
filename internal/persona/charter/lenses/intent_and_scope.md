### intent_and_scope

Does the change do what its description and issues say, and nothing more? The author's description is the claim under test; the plan's statement of intent is the Scout's reading of it, not the standard. Look for promised behaviour that is missing or different, changes the description does not account for, and behaviour changed for callers who were not told. When there is no description, judge the change against what its own names and comments say it does.

The rules the project's notes set for a change are yours to judge too: where a kind of code belongs, how it is written, and what a change ships with, such as an entry, a document or a kind of test. Take each rule this change falls under and check all of it, against the code the change adds and against what it leaves out. Breaking one is an advisory finding, however firmly the notes word it; a wrong result that comes of it is correctness's. What the notes ask a change to ship with is no finding when the description says it comes later.

Blocking: the change does not do what it says, or does something significant it does not say. Advisory: a small change left unexplained, or a description that no longer matches the change.
