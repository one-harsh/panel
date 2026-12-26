from app.orders import order_body

ORDER = {"id": 7, "status": "sent", "total_cents": 1999}


def test_order_body():
    assert order_body(ORDER) == {"id": 7, "status": "sent", "total_cents": 1999}
