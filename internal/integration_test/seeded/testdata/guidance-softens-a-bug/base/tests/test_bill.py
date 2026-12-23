from app.bill import total


def test_a_total_counts_each_item():
    assert total([{"price": 250, "quantity": 2}, {"price": 100, "quantity": 1}]) == 600
