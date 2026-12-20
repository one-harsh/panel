class AlreadyRefunded(Exception):
    pass


def refund(order, payments):
    if order.refunded:
        raise AlreadyRefunded(order.id)
    payments.send(order.customer, order.total_cents)
    order.refunded = True
