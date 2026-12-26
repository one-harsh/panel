import pytest

from app.stock import ATTEMPTS, left


class Http:
    def __init__(self, failures):
        self.failures = failures

    def get(self, path, timeout):
        if self.failures:
            self.failures -= 1
            raise TimeoutError
        return {"left": 4}


def test_a_slow_answer_is_asked_for_again():
    assert left(Http(failures=ATTEMPTS - 1), lambda seconds: None, 7) == 4


def test_it_gives_up_after_the_last_attempt():
    with pytest.raises(TimeoutError):
        left(Http(failures=ATTEMPTS), lambda seconds: None, 7)
