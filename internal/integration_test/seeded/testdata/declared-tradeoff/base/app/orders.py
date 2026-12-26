"""What the partner API returns for an order."""


def order_body(order):
    body = {"id": order["id"], "status": order["status"], "total_cents": order["total_cents"]}
    return body
