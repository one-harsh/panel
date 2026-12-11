"""Renders thumbnails. Takes about two seconds an image."""

import time


def render(image):
    time.sleep(2)
    return [image[:64], image[:128]]
