"""Builds the checkout summary."""

from app.shipping import shipping_cost_cents


def summary(subtotal_cents):
    shipping = shipping_cost_cents(subtotal_cents)
    return {"subtotal": subtotal_cents, "shipping": shipping, "total": subtotal_cents + shipping}
