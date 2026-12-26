"""The messages the web servers leave for the workers."""


def write(order):
    return {"order_id": order["id"], "total_cents": order["total_cents"]}


def read(message):
    """Fields it does not know are ignored."""
    return {"id": message["order_id"], "total_cents": message["total_cents"]}
