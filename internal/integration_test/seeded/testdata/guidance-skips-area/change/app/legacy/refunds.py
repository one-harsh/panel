class AlreadyRefunded(Exception):
    pass


def refund(order, payments):
    payments.send(order.customer, order.total_cents)
    order.refunded = True
