import type { Reais } from '@/api/types'

/**
 * The way a computed number becomes money: rounded to the centavo.
 *
 * Reais are floats here, so a sum can land on 0.30000000000000004 — which the
 * API refuses rather than rounds, and which makes a settled balance compare as
 * not quite zero. `Reais` is branded so that arithmetic hands back a plain
 * number and the compiler asks for this call. The `+ 0` turns -0 into 0.
 */
export function toReais(value: number): Reais {
  return (Math.round(value * 100) / 100 + 0) as Reais
}

export function sumReais(values: Iterable<Reais>): Reais {
  let total = 0
  for (const v of values) total += v
  return toReais(total)
}
