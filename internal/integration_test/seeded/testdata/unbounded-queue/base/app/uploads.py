"""Accepts uploaded files and turns each into thumbnails."""

from app.thumbnails import render


def handle_upload(request):
    """Called once per upload request, on the request's own thread."""
    image = request.body
    render(image)
    return {"status": "done"}
