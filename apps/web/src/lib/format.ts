import { format } from "date-fns";
import { ptBR } from "date-fns/locale";
import type { Reais } from "@/api/types";
import { toReais } from "@/lib/money";

interface FormatBRLOptions {
  /** Casas decimais. Padrão 2 — os centavos. */
  fractionDigits?: number;
  /**
   * Como resolver o que não cabe nas casas pedidas. Só tem efeito quando
   * `fractionDigits` corta parte do valor. O padrão do Intl é `halfExpand`
   * (arredondamento comercial); `expand` sempre sobe em módulo, que é o que se
   * quer quando o número é uma meta ou uma média e subestimar é pior que
   * exagerar.
   */
  roundingMode?: Intl.NumberFormatOptions["roundingMode"];
}

export function formatBRL(
  value: Reais | 0,
  { fractionDigits = 2, roundingMode }: FormatBRLOptions = {},
): string {
  // Intl rather than value.toLocaleString: this front deploys ahead of the API,
  // and a field the API does not send yet must read "R$ NaN", not take the page down.
  return new Intl.NumberFormat("pt-BR", {
    style: "currency",
    currency: "BRL",
    minimumFractionDigits: fractionDigits,
    maximumFractionDigits: fractionDigits,
    roundingMode,
  }).format(value);
}

// Formats a "yyyy-MM" key into a localized Portuguese label like "julho de 2026".
// The first letter is NOT capitalized — use Tailwind `first-letter:uppercase` at
// the render site instead.
export function formatMonthLabel(month: string): string {
  const [y, m] = month.split("-").map(Number);
  const date = new Date(y, m - 1, 1);
  return date.toLocaleDateString("pt-BR", { month: "long", year: "numeric" });
}

// The chart-axis version: "2026-12" is "dez". Built from the parts, because
// new Date("2026-12-01") is midnight UTC — still November in Brazil.
export function formatMonthShort(month: string): string {
  const [y, m] = month.split("-").map(Number);
  return format(new Date(y, m - 1, 1), "MMM", { locale: ptBR });
}

export function formatSignedBRL(value: Reais | 0): string {
  const sign = value >= 0 ? "+ " : "− ";
  return sign + formatBRL(toReais(Math.abs(value)));
}

// A pt-BR keyboard produces "1.234,56"; a numeric keypad produces "1234.56".
// The pt-BR reading wins, so "1.234" is one thousand two hundred thirty-four.
// Comma grouping is only read as such when a dotted decimal part proves it
// ("1,234.56"), because a bare "10,555" is far more likely a fumbled decimal
// than ten thousand — better rejected than off by a factor of a thousand.
// Group 1 is always the integer part (separators included), group 2 the decimals.
const AMOUNT_PATTERNS = [
  /^(\d{1,3}(?:\.\d{3})+|\d+)(?:,(\d{1,2}))?$/,
  /^(\d{1,3}(?:,\d{3})+)\.(\d{1,2})$/,
  /^(\d+)\.(\d{1,2})$/,
];

/**
 * Parses a user-typed amount in reais.
 * Returns null for anything that is not a non-negative amount — including the
 * empty string — so callers can tell "no filter" and "typed it wrong" apart
 * instead of silently dropping the input.
 */
export function parseAmount(raw: string): Reais | null {
  const text = raw.trim().replace(/^R\$/i, "").replace(/\s/g, "");
  if (text === "") return null;

  let match: RegExpExecArray | null = null;
  for (const pattern of AMOUNT_PATTERNS) {
    match = pattern.exec(text);
    if (match) break;
  }
  if (!match) return null;

  const reais = Number(match[1].replace(/[.,]/g, ""));
  return toReais(Number(`${reais}.${match[2] ?? 0}`));
}
