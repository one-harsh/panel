from app.orders import order_body

ORDER = {"id": 7, "status": "sent", "total_cents": 1999}


def test_order_body():
    assert order_body(ORDER) == {"id": 7, "status": "sent", "total_cents": 1999}


def test_a_sent_order_names_its_carrier():
    assert order_body({**ORDER, "carrier": "Fastpost"})["carrier"] == "Fastpost"


def test_an_order_with_no_carrier_yet_leaves_it_out():
    assert "carrier" not in order_body({**ORDER, "carrier": None})
