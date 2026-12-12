from app.orders import order_totals


def daily_report(orders):
    if not orders:
        return "No orders today."
    totals = order_totals(orders)
    return f"{len(totals)} orders, {sum(totals)} in total"
