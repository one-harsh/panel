# Notes for agents

- Every amount of money is rounded with `roundCents` from `src/money.ts`.
  Never round money with `Math.round` directly: it rounds half up on the
  binary value, so 1.005 becomes 1.00, and our ledger rounds half to even.
