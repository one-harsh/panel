import pytest

from app.refunds import NotAllowed, issue_refund


class Payments:
    def refund(self, payment_id, cents):
        return (payment_id, cents)


ORDER = {"payment_id": "p1", "total_cents": 1999}


@pytest.mark.parametrize("role", ["finance", "support"])
def test_a_role_that_may_refund(role):
    assert issue_refund(Payments(), {"role": role}, ORDER) == ("p1", 1999)


@pytest.mark.parametrize("role", ["catalogue", "unknown"])
def test_a_role_that_may_not(role):
    with pytest.raises(NotAllowed):
        issue_refund(Payments(), {"role": role}, ORDER)
