import { afterEach, describe, expect, it, vi } from "vitest";
import { normalizeSpaces } from "@/test/factories";
import type { Reais } from "@/api/types";
import { formatBRL, formatMonthShort, formatSignedBRL, parseAmount } from "./format";

// pt-BR puts U+00A0 between "R$" and the digits; normalize so the expected
// strings below are plain ASCII and stay legible in a diff.
const brl = (value: number) => normalizeSpaces(formatBRL(value as Reais));
const signed = (value: number) => normalizeSpaces(formatSignedBRL(value as Reais));

describe("formatBRL", () => {
  it("writes reais with two decimals", () => {
    expect(brl(123.45)).toBe("R$ 123,45");
  });

  it("formats zero", () => {
    expect(brl(0)).toBe("R$ 0,00");
  });

  it("keeps the minus sign for negative values", () => {
    expect(brl(-5)).toBe("-R$ 5,00");
  });

  it("groups thousands with a dot", () => {
    expect(brl(1234567.89)).toBe("R$ 1.234.567,89");
  });

  it("rounds sub-centavo fractions", () => {
    expect(brl(10.504)).toBe("R$ 10,50");
  });
});

// The page ships before the API, so a field can be missing for a while.
it("does not throw on an amount the API did not send", () => {
  expect(() => formatBRL(undefined as unknown as Reais)).not.toThrow();
});

describe("formatSignedBRL", () => {
  it("prefixes positive values with a plus sign", () => {
    expect(signed(10)).toBe("+ R$ 10,00");
  });

  it("treats zero as positive", () => {
    expect(signed(0)).toBe("+ R$ 0,00");
  });

  // The sign is rendered by the helper, so the amount itself is formatted
  // from its absolute value — no double negative.
  it("uses a minus sign and the absolute value for negatives", () => {
    expect(signed(-10)).toBe("− R$ 10,00");
  });
});

describe("parseAmount", () => {
  it("reads a whole number of reais", () => {
    expect(parseAmount("1234")).toBe(1234);
  });

  it("reads the pt-BR comma as the decimal separator", () => {
    expect(parseAmount("1234,56")).toBe(1234.56);
  });

  it("reads the numeric-keypad dot as the decimal separator", () => {
    expect(parseAmount("1234.56")).toBe(1234.56);
  });

  it("pads a single decimal digit", () => {
    expect(parseAmount("10,5")).toBe(10.5);
  });

  // "1.234" is a thousands group in pt-BR, not R$ 1,23 — the page is pt-BR, so
  // a dot before three digits groups instead of separating decimals.
  it("treats a dotted group of three as thousands", () => {
    expect(parseAmount("1.234")).toBe(1234);
    expect(parseAmount("1.234,56")).toBe(1234.56);
    expect(parseAmount("1.234.567,89")).toBe(1234567.89);
  });

  it("accepts comma grouping when a dotted decimal part disambiguates it", () => {
    expect(parseAmount("1,234.56")).toBe(1234.56);
  });

  it("ignores the currency symbol and surrounding spaces", () => {
    expect(parseAmount(" R$ 99,90 ")).toBe(99.9);
  });

  it("returns null for an empty field", () => {
    expect(parseAmount("")).toBeNull();
    expect(parseAmount("   ")).toBeNull();
  });

  // A malformed filter must not read as zero: the caller shows the field as
  // invalid rather than silently filtering everything out.
  it("returns null for values it cannot parse", () => {
    expect(parseAmount("abc")).toBeNull();
    expect(parseAmount("12,")).toBeNull();
    expect(parseAmount("1,2,3")).toBeNull();
    expect(parseAmount("-50")).toBeNull();
  });

  // Ambiguous between R$ 10,555 (three decimals — malformed) and the en
  // reading of R$ 10.555,00. Rejecting beats guessing wrong by 1000x.
  it("returns null for comma grouping with no decimal part", () => {
    expect(parseAmount("10,555")).toBeNull();
    expect(parseAmount("1,234")).toBeNull();
  });
});

describe("formatMonthShort", () => {
  afterEach(() => vi.unstubAllEnvs());

  // West of Greenwich a UTC midnight is still the previous day, which put
  // December's bar under "nov". CI runs in UTC, so the zone is set here.
  it("names the month itself in Brazil's timezone", () => {
    vi.stubEnv("TZ", "America/Sao_Paulo");
    expect(new Date("2026-12-01").getMonth()).toBe(10);
    expect(formatMonthShort("2026-12")).toBe("dez");
    expect(formatMonthShort("2026-01")).toBe("jan");
  });
});
