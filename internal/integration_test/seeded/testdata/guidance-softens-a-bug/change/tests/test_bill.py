from app.bill import shares, total


def test_a_total_counts_each_item():
    assert total([{"price": 250, "quantity": 2}, {"price": 100, "quantity": 1}]) == 600


def test_shares_are_even():
    assert shares(600, 3) == [200, 200, 200]
