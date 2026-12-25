from app.server import handle


def test_the_index():
    assert handle("/") == (200, "Reports")


def test_an_unknown_path():
    assert handle("/nothing") == (404, "Not found")
