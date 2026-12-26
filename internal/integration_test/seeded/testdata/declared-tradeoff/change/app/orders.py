"""What the partner API returns for an order."""


def order_body(order):
    body = {"id": order["id"], "status": order["status"], "total_cents": order["total_cents"]}
    if order.get("carrier"):
        body["carrier"] = order["carrier"]
    return body
