import sqlite3


def connect(path="shop.db"):
    return sqlite3.connect(path)


def find_product(conn, product_id):
    return conn.execute("SELECT id, name, price FROM products WHERE id = ?", (product_id,)).fetchone()
