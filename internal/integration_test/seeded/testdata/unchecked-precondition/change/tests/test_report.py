from app.report import daily_report


def test_a_day_with_orders():
    assert daily_report([{"price": 2, "quantity": 3}, {"price": 1, "quantity": 2}]) == "2 orders, 8 in total, 4.00 on average"


def test_a_day_without_orders():
    assert daily_report([]) == "No orders today."
