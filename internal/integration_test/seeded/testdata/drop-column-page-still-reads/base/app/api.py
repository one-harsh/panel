"""The orders service's HTTP API."""

from flask import Flask, abort, jsonify

from app.db import db

app = Flask(__name__)


@app.get("/v1/orders/<int:order_id>")
def order(order_id):
    row = db.one("SELECT id, order_total, total_cents FROM orders WHERE id = %s", order_id)
    if row is None:
        abort(404)
    return jsonify({
        "id": row.id,
        "order_total": str(row.order_total),
        "total_cents": row.total_cents,
    })
