import { toReais } from "@/lib/money";
import { describe, expect, it } from "vitest";
import { cashWeekDays, cashWeekPeaks, cashWeekSeries, firstNegative } from "./cashWeek";
import type { DayCash } from "@/api/types";

const day = (date: string, o: Partial<DayCash> = {}): DayCash => ({
  date,
  balance: toReais(5000),
  scheduledIn: toReais(0),
  scheduledOut: toReais(0),
  expectedIn: toReais(0),
  ...o,
});

/** A month's forecast running either side of the 5th. */
const forecast: DayCash[] = [
  day("2026-08-03"),
  day("2026-08-04"),
  day("2026-08-05", { scheduledIn: toReais(300), expectedIn: toReais(950), scheduledOut: toReais(150) }),
  day("2026-08-06", { expectedIn: toReais(1180) }),
  day("2026-08-07", { expectedIn: toReais(1100), scheduledOut: toReais(620) }),
  day("2026-08-08", { expectedIn: toReais(1480), scheduledOut: toReais(8500), balance: toReais(-400) }),
  day("2026-08-09", { expectedIn: toReais(600) }),
  day("2026-08-10", { expectedIn: toReais(1220) }),
  day("2026-08-11", { expectedIn: toReais(1190) }),
  day("2026-08-12", { expectedIn: toReais(1210) }),
];

describe("cashWeekDays", () => {
  it("opens on yesterday and runs one day past today", () => {
    // Ontem, hoje, amanhã. It ran five days ahead, and seven pairs of bars in
    // the width of a phone are about eight points each, under labels that have
    // to alternate to fit.
    const days = cashWeekDays(forecast, "2026-08-05");

    expect(days.map((d) => d.date)).toEqual(["2026-08-04", "2026-08-05", "2026-08-06"]);
    // Yesterday is the anchor: the other two columns carry an amber estimate,
    // and one real day is what lets a reader judge whether they look sane.
    expect(days[0].isPast).toBe(true);
    expect(days[1].isToday).toBe(true);
    expect(days.filter((d) => d.isPast)).toHaveLength(1);
  });

  it("opens on today when yesterday belongs to another month", () => {
    // This forecast covers one calendar month, so on the 1st there is no
    // yesterday inside it — the window keeps its shape instead of reaching
    // for a day the series does not have.
    const august = cashWeekDays(forecast, "2026-08-03");

    expect(august[0].date).toBe("2026-08-03");
    expect(august[0].isToday).toBe(true);
  });

  it("adds booked and expected into the day's inflow", () => {
    const today = cashWeekDays(forecast, "2026-08-05")[1];

    // One bar, two parts: together they are what lands, and they stay
    // separable because only one of them is a fact.
    expect(today.totalIn).toBe(1250);
  });

  it("has nothing to show for a month that has closed", () => {
    // Its final days are not "os próximos dias", and showing them under that
    // heading would date-shift the whole card.
    expect(cashWeekDays(forecast, "2026-09-01")).toHaveLength(0);
  });

  it("shows what is left when the month ends inside the window", () => {
    // The 12th is the forecast's last day: there is no tomorrow to draw, and
    // the card shows the two days it has rather than reaching into a month
    // this series does not cover.
    expect(cashWeekDays(forecast, "2026-08-12").map((d) => d.date)).toEqual([
      "2026-08-11", "2026-08-12",
    ]);
  });
});

describe("cashWeekPeaks", () => {
  it("draws both bars against one ceiling", () => {
    // The 8th, where the R$ 8.500,00 payroll falls due.
    const { maxIn, maxOut, ceiling } = cashWeekPeaks(cashWeekDays(forecast, "2026-08-08"));

    expect(maxIn).toBe(1480);
    expect(maxOut).toBe(8500);
    // Side by side on one baseline, two bars are read as comparable whether or
    // not they are — so the bill and the takings share a scale, and the week's
    // R$ 8.500,00 payroll is what both are measured against.
    expect(ceiling).toBe(8500);
  });

  it("takes the ceiling from the inflow when nothing big falls due", () => {
    const quietBills = cashWeekDays(
      [day("2026-08-05", { expectedIn: toReais(1300) }), day("2026-08-06", { scheduledOut: toReais(40) })],
      "2026-08-05",
    );

    expect(cashWeekPeaks(quietBills).ceiling).toBe(1300);
  });

  it("is zero throughout when nothing moves", () => {
    const quiet = cashWeekDays([day("2026-08-05"), day("2026-08-06")], "2026-08-05");

    // The card renders an empty state off this rather than dividing by it.
    expect(cashWeekPeaks(quiet)).toEqual({ maxIn: 0, maxOut: 0, ceiling: 0 });
  });
});

describe("firstNegative", () => {
  it("names the first day ahead that goes under water", () => {
    expect(firstNegative(cashWeekDays(forecast, "2026-08-07"))?.date).toBe("2026-08-08");
  });

  it("ignores a dip that already happened", () => {
    // "Fica negativo" is a claim about what is coming. On the 9th the dip of
    // the 8th is in the window as the anchor, and it is not news to act on.
    const days = cashWeekDays(forecast, "2026-08-09");

    expect(days[0].date).toBe("2026-08-08");
    expect(days[0].balance).toBeLessThan(0);
    expect(firstNegative(days)).toBeUndefined();
  });
});

describe("cashWeekSeries", () => {
  it("names all three days rather than numbering any of them", () => {
    // The window *is* ontem/hoje/amanhã, so labelling a third of the card
    // "Qui" would make a reader count days on a card about three of them.
    const series = cashWeekSeries(cashWeekDays(forecast, "2026-08-05"));

    expect(series.map((d) => d.label)).toEqual(["Ontem", "Hoje", "Amanhã"]);
  });

  it("names no tomorrow when the window opens on today", () => {
    // On the 1st the window has no yesterday, so today is index 0 — tomorrow is
    // still the day after it, not the day at index 1 of a shifted window.
    const series = cashWeekSeries(cashWeekDays(forecast, "2026-08-03"));

    expect(series[0].label).toBe("Hoje");
    expect(series[1].label).toBe("Amanhã");
  });

  it("splits the inflow into booked and expected, in reais", () => {
    const today = cashWeekSeries(cashWeekDays(forecast, "2026-08-05"))[1];

    expect(today["Entrada lançada"]).toBe(300);
    expect(today["Entrada esperada"]).toBe(950);
    expect(today["Saída"]).toBe(150);
  });

  it("carries the balance at the end of each day", () => {
    // The bars say what moves; only this says whether the account survives it.
    // Read on the 7th, so tomorrow is the 8th — the day the payroll takes the
    // account under water.
    const series = cashWeekSeries(cashWeekDays(forecast, "2026-08-07"));

    expect(series.map((d) => d["Saldo projetado"])).toEqual([5000, 5000, -400]);
  });

  it("leaves a closed day with no expected inflow at all", () => {
    // The backend credits an ordinary day's receipts only from today on, so a
    // past column is green and red and nothing else — which is what makes it
    // readable as the anchor.
    expect(cashWeekSeries(cashWeekDays(forecast, "2026-08-05"))[0]["Entrada esperada"]).toBe(0);
  });
});
