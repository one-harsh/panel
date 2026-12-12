from app.orders import total


def test_total():
    assert total(2, 3) == 6


def test_bulk_discount():
    assert total(10, 10) == 90
