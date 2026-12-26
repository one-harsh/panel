"""Records payments in the ledger, which keeps three copies on three machines."""

CONFIRMING_COPIES = 2


def record(ledger, payment):
    """Returns once enough copies hold the payment; the others follow."""
    ledger.append(payment["id"], payment, copies=CONFIRMING_COPIES, timeout_s=5)
    return {"id": payment["id"], "status": "confirmed"}
