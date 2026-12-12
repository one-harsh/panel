from app.discount import discount


def total(price, quantity):
    amount = price * quantity
    if quantity >= 10:
        return discount(amount, 10)
    return amount
