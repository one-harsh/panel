### correctness

Does the code do what it claims, for every input it can receive? What it claims is what its names, comments and documentation say, and what the change's description says. Where the project's notes set how something must be done, such as how amounts are rounded or which helper computes them, code that does it another way and so gives a different result is wrong, not merely unconventional. Look at boundaries and off-by-one errors, empty and missing values, errors returned and errors ignored, resources opened and never released, arithmetic that overflows or mixes units, and callers whose assumptions the change breaks.

Where work runs concurrently, look for state shared without protection, assumptions about the order things happen in, waits that can deadlock, cancellation that is not honoured, and work that outlives whatever started it.

Where the code handles requests, queues or streams, or calls other services, ask what happens under sustained load and when a dependency is slow or down: queues or memory that grow without bound, calls with no timeout, retries with no limit or backoff, producers that can outrun their consumers.

Blocking: wrong for an input the code can receive in use. Advisory: wrong only for inputs it cannot plausibly receive, or fragile in a way that has not broken yet. Judge what the code can receive by what it accepts, not by what today's callers happen to pass: a value its parameters and options allow, and nothing rejects, can arrive. Only what the code itself rules out cannot.
