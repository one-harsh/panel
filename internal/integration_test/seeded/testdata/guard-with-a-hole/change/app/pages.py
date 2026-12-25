from app.files import PUBLISHED


def index():
    return 200, "Reports"


def download(name):
    file = PUBLISHED / name
    if not file.is_file():
        return 404, "Not found"
    return 200, file.read_text()
