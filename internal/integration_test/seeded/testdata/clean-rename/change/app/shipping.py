"""Shipping costs, in cents."""

FREE_ABOVE_CENTS = 5000
FLAT_CENTS = 499


def shipping_cost_cents(subtotal_cents):
    """What shipping costs for an order of this subtotal."""
    if subtotal_cents >= FREE_ABOVE_CENTS:
        return 0
    return FLAT_CENTS
