from app import pages
from app.routes import find


def handle(path):
    route = find(path)
    if route is None:
        return 404, "Not found"
    name, args = route
    page = getattr(pages, name, None)
    if page is None:
        return 404, "Not found"
    return page(*args)
