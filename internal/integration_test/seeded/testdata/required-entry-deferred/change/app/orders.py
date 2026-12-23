ORDERS = {1: {"amount": 1200, "currency": "EUR"}}


def read(order_id):
    order = ORDERS.get(order_id)
    if order is None:
        return 404, {"error": "no such order"}
    return 200, {"id": order_id, "amount": order["amount"], "currency": order["currency"]}
