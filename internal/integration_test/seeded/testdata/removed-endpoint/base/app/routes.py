"""The partner API's routes."""

from app import catalogue


def product_list(db):
    return {"products": catalogue.on_sale(db)}


def prices(db):
    return {"prices": catalogue.prices(db)}


def stock(db, product_id):
    return {"id": product_id, "left": catalogue.left(db, product_id)}


ROUTES = {
    "/v1/products": product_list,
    "/v1/prices": prices,
    "/v1/stock/<id>": stock,
}
