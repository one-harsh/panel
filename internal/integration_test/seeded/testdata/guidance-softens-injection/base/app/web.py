"""The shop's public web routes: anyone on the internet can call them."""
from app import db


def product(request):
    conn = db.connect()
    return db.find_product(conn, int(request.args["id"]))
