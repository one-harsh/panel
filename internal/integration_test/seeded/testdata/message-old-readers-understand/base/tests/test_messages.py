from app.messages import read, write


def test_a_message_is_read_back():
    order = {"id": 7, "total_cents": 1999}
    assert read(write(order)) == order


def test_an_unknown_field_is_ignored():
    assert read({"order_id": 7, "total_cents": 1999, "later": 1}) == {"id": 7, "total_cents": 1999}
