"""Asks the stock service how many of a product are left."""

TIMEOUT_S = 3
ATTEMPTS = 3
WAIT_S = 1


def left(http, sleep, product_id):
    """Reading changes nothing, so a failed read is safely tried again."""
    for attempt in range(1, ATTEMPTS + 1):
        try:
            return http.get(f"/stock/{product_id}", timeout=TIMEOUT_S)["left"]
        except TimeoutError:
            if attempt == ATTEMPTS:
                raise
            sleep(WAIT_S * attempt)
