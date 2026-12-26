# API for partners

`GET /v1/orders/<id>` returns an order the partner placed:

| Field | Meaning |
|---|---|
| `id` | the order's number |
| `status` | `placed`, `sent` or `delivered` |
| `total_cents` | what was charged, in cents |
| `carrier` | who delivers it; left out until the order is sent |
