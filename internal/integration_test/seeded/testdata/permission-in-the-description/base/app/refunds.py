"""Issues refunds."""

from app.roles import allowed


class NotAllowed(Exception):
    """The staff member's role does not hold the permission."""


def issue_refund(payments, staff, order):
    """Refund an order in full. The payment service refuses a second refund."""
    if not allowed(staff["role"], "refunds:issue"):
        raise NotAllowed(staff["role"])
    return payments.refund(order["payment_id"], order["total_cents"])
