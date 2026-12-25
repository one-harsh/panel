from app import pages
from app.server import handle


def test_a_published_file(tmp_path, monkeypatch):
    monkeypatch.setattr(pages, "PUBLISHED", tmp_path)
    (tmp_path / "2026-11.csv").write_text("total\n12\n")
    assert handle("/reports/2026-11.csv") == (200, "total\n12\n")


def test_a_file_that_is_not_there(tmp_path, monkeypatch):
    monkeypatch.setattr(pages, "PUBLISHED", tmp_path)
    assert handle("/reports/2026-12.csv") == (404, "Not found")
