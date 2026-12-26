# Design

## Roles

Every staff member has one role, and a role holds a fixed set of permissions.

- **Support** reads orders and issues refunds, for any order and any amount. A
  customer on the phone is refunded in the same call, without finance.
- **Finance** reads orders and issues refunds.
- **Catalogue** edits products and sees no orders.

## Refunds

A refund is always for the whole order. The payment service refuses to refund
the same payment twice, so issuing one again is harmless.
