def format_total(cents):
    if cents < 0:
        raise ValueError("a total is never negative")
    return f"{cents // 100:,}.{cents % 100:02d}"


def report_line(label, cents):
    return f"{label}: {format_total(cents)}"
