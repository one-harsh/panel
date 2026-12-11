// Rounds an amount to whole cents, half to even, as the ledger does.
export function roundCents(amount: number): number {
  const cents = amount * 100;
  const floor = Math.floor(cents);
  const diff = cents - floor;
  if (Math.abs(diff - 0.5) < 1e-9) {
    return (floor % 2 === 0 ? floor : floor + 1) / 100;
  }
  return Math.round(cents) / 100;
}
