import { describe, expect, it } from 'vitest';
import { furtherAmountText, splitCurrencyAmounts } from '../../src/lib/currencyAmounts';

describe('splitCurrencyAmounts', () => {
  it('keeps the first amount as the main figure and the rest as further currencies', () => {
    const rows = [
      { text: '€25.000,00', tone: 'positive' },
      { text: '$35,97', tone: 'positive' },
      { text: 'CHF 12,00', tone: 'positive' },
    ];

    const split = splitCurrencyAmounts(rows);

    expect(split.main).toEqual(rows[0]);
    expect(split.further).toEqual(rows.slice(1));
  });

  it('has no main figure when the list is empty', () => {
    expect(splitCurrencyAmounts([])).toEqual({ main: undefined, further: [] });
  });

  it('has no further line for a single currency', () => {
    const rows = [{ text: '€7,50', tone: 'negative' }];

    expect(splitCurrencyAmounts(rows)).toEqual({ main: rows[0], further: [] });
  });
});

describe('furtherAmountText', () => {
  it('joins a negative amount with the typographic minus and no inner sign', () => {
    expect(furtherAmountText('−$45.10')).toBe('− $45.10');
    expect(furtherAmountText('−45,10 $')).toBe('− 45,10 $');
    expect(furtherAmountText('-1.00 €')).toBe('− 1.00 €');
  });

  it('joins a zero or positive amount with a plus', () => {
    expect(furtherAmountText('500,00 $')).toBe('+ 500,00 $');
    expect(furtherAmountText('€0.00')).toBe('+ €0.00');
  });
});
