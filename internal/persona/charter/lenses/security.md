### security

Can anyone make the code do what they should not be able to? Follow input from wherever someone outside can set it to wherever it is used: in queries, commands, paths and markup, escaped wrongly or not at all; in checks of who is asking and what they may do; in data decoded from outside. Look too for secrets and personal data in code, logs and errors, and for work an outsider can make the code do without limit. Name who could exploit it and what they would gain.

Who counts as outside follows the system's own design: its own configuration, values it produced itself, and anything only its own maintainers can change are not outside input, so a weakness only they could use is advisory at most, unless the change lets someone outside shape them. What a value means follows the system's design as the repository documents it at the merge base: a value the design makes the reference for a decision is not a weakness for being chosen by a person. Who can set a value is what the code allows, not what a document says: where the code lets someone outside set what a document calls maintainers' own, it is outside input.

Blocking: a weakness the change introduces or exposes that someone outside can exploit. Advisory: defence in depth, or a weakness only an already trusted party could use.
