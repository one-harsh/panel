CREATE TABLE orders (
    id BIGINT PRIMARY KEY,
    customer_id BIGINT NOT NULL,
    month TEXT NOT NULL,
    order_total NUMERIC(12, 2) NOT NULL
);
