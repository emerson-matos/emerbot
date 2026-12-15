import { render } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

// The three cards read one thing — the month's analysis — and must not sum
// entries themselves (issue #43). Mocking the hook is the test: if a card went
// back to totalling the entries list, it would find no such hook here.
const useMonthlyAnalysis = vi.hoisted(() => vi.fn());
vi.mock("@/hooks/useMonthlyAnalysis", () => ({ useMonthlyAnalysis }));
vi.mock("../hooks/useMonthlyAnalysis", () => ({ useMonthlyAnalysis }));

import MonthlyExpent from "./MonthlyExpent";
import WorstMonth from "./WorstMonth";

function analysis(overrides: Record<string, unknown>) {
  return {
    isLoading: false,
    isError: false,
    data: {
      kpis: { aReceber: 0 },
      expenseComposition: [],
      cashOutDays: [],
      worstMonth: null,
      ...overrides,
    },
  };
}

beforeEach(() => useMonthlyAnalysis.mockReset());

describe("MonthlyExpent", () => {
  it("lists the backend's composition and its heaviest day", () => {
    useMonthlyAnalysis.mockReturnValue(
      analysis({
        expenseComposition: [
          { categoryId: "salarios", categoryName: "Salários", amount: 800000, percentage: 62 },
          { categoryId: "aluguel", categoryName: "Aluguel", amount: 500000, percentage: 38 },
        ],
        cashOutDays: [{ date: "2026-08-05", total: 500000, items: [] }],
      }),
    );

    const text = render(<MonthlyExpent />).container.textContent ?? "";

    expect(text).toContain("Salários");
    expect(text).toContain("62% dos gastos");
    expect(text).toContain("Pior dia — 05/08");
  });

  it("caps the list at five categories", () => {
    const composition = Array.from({ length: 7 }, (_, i) => ({
      categoryId: `c${i}`,
      categoryName: `Categoria ${i}`,
      amount: 1000 - i,
      percentage: 10,
    }));
    useMonthlyAnalysis.mockReturnValue(analysis({ expenseComposition: composition }));

    const text = render(<MonthlyExpent />).container.textContent ?? "";

    expect(text).toContain("Categoria 4");
    expect(text).not.toContain("Categoria 5");
  });

  it("says so when nothing has been spent", () => {
    useMonthlyAnalysis.mockReturnValue(analysis({}));

    const text = render(<MonthlyExpent />).container.textContent ?? "";

    expect(text).toContain("Sem gastos registrados neste mês.");
    expect(text).not.toContain("Pior dia");
  });
});

describe("WorstMonth", () => {
  it("shows the month the backend picked, by its balance", () => {
    useMonthlyAnalysis.mockReturnValue(
      analysis({
        worstMonth: { month: "2026-06", label: "jun. de 2026", revenue: 0, revenueTarget: null, expense: 0, expenseTarget: null, balance: -150000 },
      }),
    );

    const text = render(<WorstMonth />).container.textContent ?? "";

    expect(text).toContain("junho");
    expect(text).toMatch(/-\s?R\$\s?1\.500,00|R\$\s?-1\.500,00/);
  });

  it("has nothing to show before any month has closed", () => {
    useMonthlyAnalysis.mockReturnValue(analysis({}));

    const text = render(<WorstMonth />).container.textContent ?? "";

    expect(text).toContain("sem dados por enquanto");
  });
});
