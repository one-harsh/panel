from app.events import publish


class Stream:
    def __init__(self):
        self.keys = []

    def send(self, topic, key, value):
        self.keys.append(key)


def test_events_are_spread_by_customer():
    stream = Stream()
    publish(stream, {"id": "e1", "customer_id": "c1", "kind": "placed"})
    publish(stream, {"id": "e2", "customer_id": "c1", "kind": "cancelled"})
    assert stream.keys == ["c1", "c1"]
