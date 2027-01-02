# Terminal adapter threat model

The terminal adapter prints a review, and can save it as a report. It holds no credential and contacts no host. It trusts Panel and the paths the operator gives it, and treats all text in a review as hostile. [Panel's threat model](../../THREAT-MODEL.md) covers the rest.

| | Threat | What the adapter does | What remains |
|---|---|---|---|
| T-01 | Control characters change the display, reach the clipboard or disguise a finding | Replaces them, and characters that reverse the reading direction | The terminal itself is trusted |
| T-02 | Markup in a finding fakes a verdict or changes what the report says | Escapes all text from the review. Only the adapter writes the verdict | |
| T-03 | Writing the report discloses it, or overwrites another file | Creates new files for their owner only | An existing file keeps its permissions, and a link at that path is followed. Choose a folder only you can write to |
| T-04 | The review shown belongs to another change | Checks that it matches the change it was started for | |
