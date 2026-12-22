def charge(card, price_cents, gateway):
    """Charges the card; the gateway takes integer cents."""
    return gateway.charge(card, price_cents)
