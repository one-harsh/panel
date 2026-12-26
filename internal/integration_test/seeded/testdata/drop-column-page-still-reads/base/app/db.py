"""The service's connection to its database."""

import os

from shopdb import connect

db = connect(os.environ["DATABASE_URL"])
