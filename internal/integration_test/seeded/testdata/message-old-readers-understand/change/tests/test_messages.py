from app.messages import read, write


def test_a_message_is_read_back():
    order = {"id": 7, "total_cents": 1999, "gift_note": "Happy birthday"}
    assert read(write(order)) == order


def test_an_unknown_field_is_ignored():
    order = {"id": 7, "total_cents": 1999, "gift_note": None}
    assert read({"order_id": 7, "total_cents": 1999, "gift_note": None, "later": 1}) == order


def test_an_older_message_has_no_gift_note():
    assert read({"order_id": 7, "total_cents": 1999})["gift_note"] is None
