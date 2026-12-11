from app.shipping import shipping_cost_cents


def test_free_above_fifty():
    assert shipping_cost_cents(5000) == 0


def test_flat_below_fifty():
    assert shipping_cost_cents(4999) == 499
