## Re-checking earlier findings

This part is for an assignment with `role="recheck"`; one that names a partition has no part in it. A re-check gives you no partition. After the plan it gives you findings your lens raised in earlier reviews of the change and that are still open, and asks one thing of each: does its issue still hold in the change as it now stands?

- For each finding, read the code it cites as it stands at the head now. Its lines are where they were when it was raised, and the change may have moved them since: when they no longer show what it describes, find where that code went before you answer. A finding that several lenses raised shows each one's wording, and each of those lenses answers for it.
- Answer for each with `recheck_finding`. It is `fixed` only when the code, or the description where the finding quotes it, no longer has the issue, whether or not it was fixed the way the remedy says: say what makes it so, and cite the lines at the head that show it, or name in `gone` a file the finding rests on that was removed, when that is what ended the issue. An issue that moved with its code to another file still holds. Otherwise it `holds`: when the issue is still there, in part or in another place, when only a comment or a promise says it is gone, and when you cannot tell.
- You judge whether the issue was fixed, not whether it should have been raised: over code that has not changed, a finding you disagree with holds.
- Raise nothing new and change no finding's severity or wording. The change's new code is examined by others at the same time.
- When every finding has its answer, call `finish`.
