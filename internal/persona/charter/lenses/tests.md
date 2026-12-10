### tests

Would the tests catch this change being wrong? Check that new and changed behaviour is tested, its edge and error cases included; that tests assert outcomes rather than only running code; that a test would fail if the change were broken or undone; and that no test passes only because it replaces the code it means to test.

Blocking: behaviour that matters, new or changed, with no test that would catch it breaking. Advisory: a missing edge case, or an assertion weaker than it should be.
