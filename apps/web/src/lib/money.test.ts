import { describe, expect, it } from 'vitest'
import { sumReais, toReais } from './money'

describe('toReais', () => {
  it('rounds to the centavo', () => {
    expect(toReais(19.99)).toBe(19.99)
    expect(toReais(0.1 + 0.2)).toBe(0.3)
    expect(toReais(-0.05)).toBe(-0.05)
  })

  // A residue of float arithmetic must not sign a zero.
  it('never answers negative zero', () => {
    expect(Object.is(toReais(-1e-12), 0)).toBe(true)
  })

  // What the API accepts: at most two decimals once serialized.
  it('serializes every centavo with at most two decimals', () => {
    for (let c = 0; c <= 100_000; c++) {
      if (!/^\d+(\.\d{1,2})?$/.test(JSON.stringify(toReais(c / 100)))) throw new Error(`centavos ${c}`)
    }
  })
})

describe('sumReais', () => {
  it('adds without accumulating float error', () => {
    expect(sumReais(Array.from({ length: 1000 }, () => toReais(0.1)))).toBe(100)
    expect(sumReais([])).toBe(0)
  })
})
