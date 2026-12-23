"""Amounts are whole cents."""


def total(items):
    return sum(item["price"] * item["quantity"] for item in items)


def shares(amount, people):
    """What each person pays to cover amount; people is at least one."""
    return [amount // people] * people
