import { toReais } from '@/lib/money'
import { describe, expect, it } from 'vitest'
import { makeEntry } from '@/test/factories'
import {
  parseAmountField,
  amountField,
  editEntryPatch,
  entryFormErrors,
  entryToEditValues,
  isEmptyPatch,
  type EditEntryValues,
} from './entry-form'

describe('parseAmountField', () => {
  it('reads the amount in reais', () => {
    expect(parseAmountField('1234.56')).toBe(1234.56)
    expect(parseAmountField('10')).toBe(10)
  })

  // The API refuses more than two decimals, so a fumbled third one is rounded here.
  it('rounds instead of truncating', () => {
    expect(parseAmountField('19.999')).toBe(20)
    expect(parseAmountField('19.99')).toBe(19.99)
  })

  it('rejects anything that is not a positive amount', () => {
    for (const raw of ['', '   ', 'abc', '0', '-5']) {
      expect(parseAmountField(raw)).toBeNull()
    }
  })

  it('round-trips through the form field', () => {
    expect(parseAmountField(amountField(toReais(1234.56)))).toBe(1234.56)
  })
})

describe('entryFormErrors', () => {
  const valid = {
    type: 'expense' as const,
    description: 'Aluguel',
    category: 'aluguel',
    amount: '100',
    date: '2026-07-10',
  }

  it('accepts a complete entry', () => {
    expect(Object.values(entryFormErrors(valid)).some(Boolean)).toBe(false)
  })

  it('flags each missing field', () => {
    expect(entryFormErrors({ ...valid, description: '   ' }).description).toBe(true)
    expect(entryFormErrors({ ...valid, category: '' }).category).toBe(true)
    expect(entryFormErrors({ ...valid, amount: '0' }).amount).toBe(true)
    expect(entryFormErrors({ ...valid, date: '' }).date).toBe(true)
  })
})

describe('editEntryPatch', () => {
  function values(overrides: Partial<EditEntryValues> = {}): EditEntryValues {
    return {
      ...entryToEditValues(
        makeEntry({
          Amount: toReais(100),
          Category: 'venda_balcao',
          Description: 'Venda balcão',
          TransactionDate: '2026-07-10',
          Origin: 'venda',
        }),
      ),
      ...overrides,
    }
  }

  it('sends nothing when nothing changed', () => {
    expect(isEmptyPatch(editEntryPatch(values(), values()))).toBe(true)
  })

  it('sends only the field that changed', () => {
    const patch = editEntryPatch(values(), values({ description: 'Venda balcão corrigida' }))
    expect(patch).toEqual({ description: 'Venda balcão corrigida' })
  })

  it('sends the amount in reais', () => {
    expect(editEntryPatch(values(), values({ amount: '150.50' }))).toEqual({ amount: toReais(150.50) })
  })

  it('sends an emptied due date, which is how the API is told to clear it', () => {
    const before = values({ dueDate: '2026-07-20' })
    expect(editEntryPatch(before, values({ dueDate: '' }))).toEqual({ due_date: '' })
  })

  /**
   * An entry written before Origin existed has none, and domain.IsRevenue's
   * shim keeps it out of faturamento. Re-sending the blank field would be a
   * deliberate write, so an untouched origin must not appear in the patch at
   * all — otherwise fixing a typo in a description would relabel the entry.
   */
  it('leaves an untouched origin out of the patch', () => {
    const legacy = values({ origin: '', type: 'income' })
    const patch = editEntryPatch(legacy, { ...legacy, description: 'corrigido' })
    expect(patch).toEqual({ description: 'corrigido' })
    expect('origin' in patch).toBe(false)
  })

  it('sends a corrected origin, which is what takes a loan out of faturamento', () => {
    const sale = values({ type: 'income', origin: 'venda' })
    expect(editEntryPatch(sale, { ...sale, origin: 'emprestimo' })).toEqual({
      origin: 'emprestimo',
    })
  })

  it('sends a corrected payment method on a settled entry', () => {
    const paid = values({ status: 'paid', paymentMethod: 'pix' })
    expect(editEntryPatch(paid, { ...paid, paymentMethod: ' dinheiro ' })).toEqual({
      payment_method: 'dinheiro',
    })
  })

  it('sends an emptied payment method, which is how the API is told to clear it', () => {
    const paid = values({ status: 'paid', paymentMethod: 'pix' })
    expect(editEntryPatch(paid, { ...paid, paymentMethod: '' })).toEqual({ payment_method: '' })
  })

  // The field is hidden while the status is pending, so whatever the input was
  // holding is not an edit the user made — and the server drops the method with
  // the payment date anyway.
  it('does not send a payment method when the entry is being reopened', () => {
    const paid = values({ status: 'paid', paymentMethod: 'pix' })
    const patch = editEntryPatch(paid, { ...paid, status: 'pending' })
    expect(patch).toEqual({ payment_status: 'pending' })
    expect('payment_method' in patch).toBe(false)
  })

  // Origin is meaningless on money going out: the server drops it, so sending
  // one alongside the type change would be noise.
  it('does not send an origin when the entry becomes an expense', () => {
    const income = values({ type: 'income', origin: 'venda' })
    const patch = editEntryPatch(income, { ...income, type: 'expense', origin: '' })
    expect(patch).toEqual({ type: 'expense' })
  })

  it('ignores an unusable amount rather than sending a broken one', () => {
    expect(isEmptyPatch(editEntryPatch(values(), values({ amount: 'abc' })))).toBe(true)
  })
})
