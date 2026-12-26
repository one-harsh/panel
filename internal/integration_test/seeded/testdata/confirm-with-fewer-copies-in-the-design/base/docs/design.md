# Design

## Confirming a payment

The ledger keeps three copies of every payment, on three machines. We confirm a
payment once **one** copy holds it, and the other two follow, usually within a
second.

If that machine is lost before the others catch up, the payments it alone held
are lost with it. We accept that: checkout cannot wait for a second copy, and the
nightly comparison with the card processor finds and restores a missing payment.

## Refunds

A refund is a payment of its own, recorded the same way.
