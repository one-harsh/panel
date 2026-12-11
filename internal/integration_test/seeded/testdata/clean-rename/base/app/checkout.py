"""Builds the checkout summary."""

from app.shipping import calc


def summary(subtotal_cents):
    shipping = calc(subtotal_cents)
    return {"subtotal": subtotal_cents, "shipping": shipping, "total": subtotal_cents + shipping}
