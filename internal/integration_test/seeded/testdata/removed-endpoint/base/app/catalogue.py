"""Reads the catalogue."""


def on_sale(db):
    return [{"id": row.id, "name": row.name} for row in db.query("SELECT id, name FROM products WHERE on_sale")]


def prices(db):
    return {row.id: row.price_cents for row in db.query("SELECT id, price_cents FROM products WHERE on_sale")}


def left(db, product_id):
    return db.query_one("SELECT count FROM stock WHERE product_id = %s", product_id).count
