"""Accepts uploaded files and turns each into thumbnails."""

import queue
import threading

from app.thumbnails import render

pending = queue.Queue()


def _work():
    while True:
        image = pending.get()
        render(image)
        pending.task_done()


threading.Thread(target=_work, daemon=True).start()


def handle_upload(request):
    """Called once per upload request, on the request's own thread."""
    pending.put(request.body)
    return {"status": "accepted"}
