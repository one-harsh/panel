"""Sends mail through the shop's own mail server."""

URL = "https://mail.internal.shop.example/send"


def welcome(http, customer):
    http.post(URL, json={"to": customer["email"], "template": "welcome"}, timeout=5)
