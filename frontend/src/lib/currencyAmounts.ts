/**
 * Splits a DTO amount list into the figure's main line and the further
 * currencies. Views order the list primary currency first; when no currency
 * can be identified in the DTO, the first entry stays the main figure.
 */
export type CurrencyAmountSplit<T> = {
  main: T | undefined;
  further: T[];
};

export function splitCurrencyAmounts<T>(rows: readonly T[]): CurrencyAmountSplit<T> {
  if (rows.length === 0) {
    return { main: undefined, further: [] };
  }
  return { main: rows[0], further: rows.slice(1) };
}

/**
 * Joins a further-currency amount to the figure arithmetically: a positive
 * amount reads "+ 500,00 $", a negative one "− 45,10 $". The amount keeps its
 * own text but loses its sign; the joiner carries it.
 */
export function furtherAmountText(text: string): string {
  if (text.startsWith('\u2212') || text.startsWith('-')) {
    return `\u2212 ${text.slice(1)}`;
  }
  return `+ ${text}`;
}
