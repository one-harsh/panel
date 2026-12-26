# API for partners

Partners call these with the key they were given. We tell every partner before
an endpoint changes.

| Endpoint | Returns |
|---|---|
| `GET /v1/products` | every product on sale |
| `GET /v1/prices` | every product's price, in cents |
| `GET /v1/stock/<id>` | how many of a product are left |
