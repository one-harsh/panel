"""The messages the web servers leave for the workers."""


def write(order):
    return {"order_id": order["id"], "total_cents": order["total_cents"], "gift_note": order["gift_note"]}


def read(message):
    """Fields it does not know are ignored; an older message has no gift note."""
    return {
        "id": message["order_id"],
        "total_cents": message["total_cents"],
        "gift_note": message.get("gift_note"),
    }
