from app.orders import read


def test_an_order_is_read_by_id():
    assert read(1) == (200, {"id": 1, "amount": 1200, "currency": "EUR"})


def test_an_unknown_order_is_not_found():
    assert read(2) == (404, {"error": "no such order"})
