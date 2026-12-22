from app.payments import charge


def checkout(cart, card, gateway):
    total = sum(item.price_cents * item.quantity for item in cart) / 100
    return charge(card, total, gateway)
