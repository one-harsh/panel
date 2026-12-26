ALTER TABLE orders ADD COLUMN total_cents BIGINT;
UPDATE orders SET total_cents = ROUND(order_total * 100);
ALTER TABLE orders ALTER COLUMN total_cents SET NOT NULL;
ALTER TABLE orders ALTER COLUMN order_total DROP NOT NULL;
