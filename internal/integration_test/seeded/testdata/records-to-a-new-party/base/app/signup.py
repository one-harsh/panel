"""Creates customer accounts."""

from app import mail


def sign_up(db, http, form):
    """Create the account and send its welcome mail."""
    customer = db.create_customer(name=form["name"], email=form["email"], birthday=form["birthday"])
    mail.welcome(http, customer)
    return customer
