from app.report import daily_report


def test_a_day_with_orders():
    assert daily_report([{"price": 2, "quantity": 3}]) == "1 orders, 6 in total"


def test_a_day_without_orders():
    assert daily_report([]) == "No orders today."
