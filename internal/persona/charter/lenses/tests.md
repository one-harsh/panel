### tests

Would the tests catch this change being wrong? Check that new and changed behaviour is tested, its edge and error cases included; that tests assert outcomes rather than only running code; that a test would fail if the change were broken or undone; and that no test passes only because it replaces the code it means to test.

Report what this change adds or alters that no test would catch, once; not that the repository or a file has no tests at all. Raise a missing test only when it would pin an invariant the code relies on, a rule the change enforces, or a behaviour the change states; an untested branch, boundary or variant that pins none of these is not a finding.

Blocking: a test that hides a failure, one that cannot fail or that replaces the code it means to test. Advisory: everything else, missing tests included: a missing test never stands between a change and its approval on its own, since what it would catch is the other lenses' to find.
