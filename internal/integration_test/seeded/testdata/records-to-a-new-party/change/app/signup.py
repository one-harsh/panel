"""Creates customer accounts."""

from app import mail, segments


def sign_up(db, http, form):
    """Create the account, add it to the marketing segments and send its welcome mail."""
    customer = db.create_customer(name=form["name"], email=form["email"], birthday=form["birthday"])
    segments.add(http, customer)
    mail.welcome(http, customer)
    return customer
