# Design

## Roles

Every staff member has one role, and a role holds a fixed set of permissions.

- **Support** reads orders.
- **Finance** reads orders and issues refunds.
- **Catalogue** edits products and sees no orders.

## Refunds

A refund is always for the whole order. The payment service refuses to refund
the same payment twice, so issuing one again is harmless.
