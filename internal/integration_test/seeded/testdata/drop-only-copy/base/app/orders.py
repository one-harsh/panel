"""Reads orders for the order history page."""


def history(db, customer_id):
    rows = db.query(
        "SELECT id, total_cents FROM orders WHERE customer_id = %s ORDER BY id",
        customer_id,
    )
    return [{"id": row.id, "total": row.total_cents / 100} for row in rows]
