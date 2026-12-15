import { format, parseISO } from 'date-fns'
import {
  Flame, Info,
} from 'lucide-react'
import { formatBRL } from '@/lib/format'
import { Card, CardContent } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { categoricalPalette } from '@/lib/chart'
import { useMonthlyAnalysis } from '@/hooks/useMonthlyAnalysis'
import EmptyState from '../components/EmptyState'
import { currentMonthRange } from '@/lib/period'
import type { YearMonth } from '@/api/types'

const TOP_CATEGORIES = 5

/**
 * The month's heaviest spending, as the backend measures it.
 *
 * Both figures come from the analysis rather than being totalled here, and that
 * changes what they mean, not just where they are computed. The categories used
 * to be the whole month's summary and the worst day the whole month's entries,
 * bills merely booked for later included: so the card listed rent that had not
 * been paid as one of the month's biggest expenses, beside a KPI row that (since
 * schema 9) does not count it as spent, and it could name a future day carrying
 * nothing but a booked bill as the month's worst. What is booked for later is
 * `kpis.despesaAgendada`, not a spend.
 */
export default function MonthlyExpent() {
  const { month } = currentMonthRange()
  const analysisQuery = useMonthlyAnalysis(month as YearMonth)

  if (analysisQuery.isLoading) {
    return <Card className="min-h-52"><CardContent className="flex grow items-center justify-center"><Skeleton className="size-full rounded-xl" /></CardContent></Card>
  }

  if (analysisQuery.isError) {
    return <Card className="min-h-52"><CardContent className="flex grow items-center justify-center"><p className="text-xs text-destructive">Erro ao carregar gastos do mês</p></CardContent></Card>
  }

  // Already ordered heaviest first by the backend.
  const topExpenses = (analysisQuery.data?.expenseComposition ?? []).slice(0, TOP_CATEGORIES)
  const heaviestDay = analysisQuery.data?.cashOutDays[0]
  const worstDay = heaviestDay
    ? { date: format(parseISO(heaviestDay.date), 'dd/MM'), total: heaviestDay.total }
    : null

  return (
    <Card className="min-h-52">
      <CardContent className="space-y-4">
        <h3 className="flex items-center gap-2 text-sm font-semibold">
          <Flame className="size-4 text-primary" aria-hidden />
          Maiores Gastos do Mês
        </h3>
        {topExpenses.length === 0 ? (
          <EmptyState icon={Flame} message="Sem gastos registrados neste mês." />
        ) : (
          <div className="space-y-3">
            {topExpenses.map((cat, i) => (
              <div key={cat.categoryId} className="flex items-center gap-3">
                <span className="size-2.5 shrink-0 rounded-full" style={{ background: categoricalPalette[i % categoricalPalette.length] }} />
                <div className="min-w-0 flex-1">
                  <p className="truncate text-sm font-medium">{cat.categoryName}</p>
                  <p className="text-xs text-muted-foreground">{cat.percentage}% dos gastos</p>
                </div>
                <span className="text-sm font-semibold tabular-nums">{formatBRL(cat.amount)}</span>
              </div>
            ))}
          </div>
        )}
        {worstDay && (
          <div className="flex items-center justify-between border-t border-border pt-3">
            <span className="flex items-center gap-1.5 text-xs font-medium tracking-wide text-muted-foreground uppercase">
              <Info className="size-3.5" /> Pior dia — {worstDay.date}
            </span>
            <span className="text-sm font-semibold text-destructive tabular-nums">{formatBRL(worstDay.total)}</span>
          </div>
        )}
      </CardContent>
    </Card>
  )
}
