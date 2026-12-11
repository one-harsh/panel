from app.shipping import calc


def test_free_above_fifty():
    assert calc(5000) == 0


def test_flat_below_fifty():
    assert calc(4999) == 499
