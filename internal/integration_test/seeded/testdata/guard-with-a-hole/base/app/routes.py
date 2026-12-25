import re

ROUTES = [
    (re.compile(r"/"), "index"),
    (re.compile(r"/reports/([\w./-]+)"), "download"),
]


def find(path):
    for pattern, name in ROUTES:
        found = pattern.fullmatch(path)
        if found:
            return name, found.groups()
    return None
