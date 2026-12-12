import pytest

from app.report import format_total, report_line


def test_format_total():
    assert format_total(1999) == "19.99"
    assert format_total(5) == "0.05"
    assert format_total(123456789) == "1,234,567.89"


def test_a_negative_total_is_refused():
    with pytest.raises(ValueError):
        format_total(-1)


def test_report_line():
    assert report_line("Sales", 1999) == "Sales: 19.99"
