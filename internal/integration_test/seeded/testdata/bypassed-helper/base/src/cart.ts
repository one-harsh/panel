import { roundCents } from "./money";

export interface Line {
  price: number;
  quantity: number;
}

export function subtotal(lines: Line[]): number {
  return roundCents(lines.reduce((sum, line) => sum + line.price * line.quantity, 0));
}
