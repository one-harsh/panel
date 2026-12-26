"""Publishes what happens to orders, for the shop's other teams."""


def publish(stream, event):
    """Events with the same key go to the same partition of the stream."""
    stream.send("orders", key=event["customer_id"], value=event)
