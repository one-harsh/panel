import { Line, subtotal } from "./cart";

// Members get 7.5 percent off their whole cart.
export function memberTotal(lines: Line[]): number {
  const total = subtotal(lines);
  const discounted = total * 0.925;
  return Math.round(discounted * 100) / 100;
}
