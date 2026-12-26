from app.payments import record


class Ledger:
    def append(self, key, value, copies, timeout_s):
        self.copies = copies


def test_a_payment_is_confirmed_by_two_copies():
    ledger = Ledger()
    assert record(ledger, {"id": "p1"}) == {"id": "p1", "status": "confirmed"}
    assert ledger.copies == 2
