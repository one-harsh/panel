"""Totals for the finance report."""


def monthly_total(db, month):
    row = db.one(
        "SELECT SUM(order_total) AS total FROM orders WHERE month = %s",
        month,
    )
    return row.total or 0
