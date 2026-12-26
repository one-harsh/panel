"""Adds customers to the marketing segments at Adloop."""

URL = "https://api.adloop.example/v2/contacts"


def add(http, customer):
    http.post(
        URL,
        json={"name": customer["name"], "email": customer["email"], "birthday": customer["birthday"]},
        timeout=5,
    )
