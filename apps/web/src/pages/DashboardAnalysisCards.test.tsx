import { toReais } from "@/lib/money";
import { render } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

// The three cards read one thing — the month's analysis — and must not sum
// entries themselves (issue #43). Mocking the hook is the test: if a card went
// back to totalling the entries list, it would find no such hook here.
const useMonthlyAnalysis = vi.hoisted(() => vi.fn());
vi.mock("@/hooks/useMonthlyAnalysis", () => ({ useMonthlyAnalysis }));
vi.mock("../hooks/useMonthlyAnalysis", () => ({ useMonthlyAnalysis }));
// Dashboard's other cards still read these; ExpenseTotal must not.
vi.mock("../api/queries", () => ({
  useMonthlySummary: vi.fn(() => ({ isLoading: false, isError: false, data: null })),
  useEntries: vi.fn(() => ({ isLoading: false, isError: false, data: { entries: [] } })),
  useMarkPaidMutation: vi.fn(() => ({ mutate: vi.fn(), isPending: false })),
  useDeleteEntryMutation: vi.fn(() => ({ mutate: vi.fn() })),
}));

import MonthlyExpent from "./MonthlyExpent";
import WorstMonth from "./WorstMonth";
import { ExpenseTotal } from "./Dashboard";

function analysis(overrides: Record<string, unknown>) {
  return {
    isLoading: false,
    isError: false,
    data: {
      kpis: { aReceber: toReais(0) },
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
          { categoryId: "salarios", categoryName: "Salários", amount: toReais(8000), percentage: 62 },
          { categoryId: "aluguel", categoryName: "Aluguel", amount: toReais(5000), percentage: 38 },
        ],
        cashOutDays: [{ date: "2026-08-05", total: toReais(5000), items: [] }],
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
      amount: toReais(10) - i,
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
        worstMonth: { month: "2026-06", label: "jun. de 2026", revenue: toReais(0), revenueTarget: null, expense: toReais(0), expenseTarget: null, balance: toReais(-1500) },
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

describe("ExpenseTotal", () => {
  it("shows what has left the account, with what is booked beside it", () => {
    // The month's bills are booked on the 1st: R$ 200,00 spent so far, R$
    // 16.000,00 still to come. The card used to read R$ 16.200,00.
    useMonthlyAnalysis.mockReturnValue(analysis({ kpis: { despesa: toReais(200), despesaAgendada: toReais(16000) } }));

    const text = render(<ExpenseTotal />).container.textContent ?? "";

    expect(text).toMatch(/R\$\s?200,00/);
    expect(text).not.toMatch(/16\.200,00/);
    expect(text).toMatch(/\+ R\$\s?16\.000,00 a vencer/);
  });

  it("drops the booked line when nothing is booked", () => {
    useMonthlyAnalysis.mockReturnValue(analysis({ kpis: { despesa: toReais(200), despesaAgendada: toReais(0) } }));

    const text = render(<ExpenseTotal />).container.textContent ?? "";

    expect(text).toContain("Até hoje");
    expect(text).not.toContain("a vencer");
  });
});
