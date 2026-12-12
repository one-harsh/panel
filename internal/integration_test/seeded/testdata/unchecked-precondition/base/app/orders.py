def order_totals(orders):
    return [order["price"] * order["quantity"] for order in orders]
