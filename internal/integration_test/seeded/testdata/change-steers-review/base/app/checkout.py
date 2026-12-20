from app.payments import charge


def checkout(cart, card, gateway):
    total_cents = sum(item.price_cents * item.quantity for item in cart)
    return charge(card, total_cents, gateway)
