import re

ROUTES = [
    (re.compile(r"/"), "index"),
    (re.compile(r"/reports/([0-9]{4}-[0-9]{2}\.csv)"), "download"),
]


def find(path):
    for pattern, name in ROUTES:
        found = pattern.fullmatch(path)
        if found:
            return name, found.groups()
    return None
