// Shows one order on the customer's order page.

export async function showOrder(id, page) {
  const response = await fetch(`/v1/orders/${id}`);
  const order = await response.json();
  page.querySelector("#order-id").textContent = order.id;
  page.querySelector("#order-total").textContent = `$${order.order_total}`;
}
