# The `orders` stream

Billing, shipping and analytics read this stream from their own services.

| Field | Meaning |
|---|---|
| `id` | the event's own number |
| `customer_id` | whose order it is |
| `kind` | `placed`, `cancelled` or `sent` |

One customer's events arrive in the order they happened.
