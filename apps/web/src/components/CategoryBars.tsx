import { PieChart } from 'lucide-react'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { formatBRL } from '@/lib/format'
import { categoricalPalette } from '@/lib/chart'
import { currentMonthRange } from '@/lib/period'
import { useMonthlyAnalysis } from '@/hooks/useMonthlyAnalysis'
import type { YearMonth } from '@/api/types'
import EmptyState from './EmptyState'

/**
 * The month's spending by category, off the same `expenseComposition` the
 * "Maiores Gastos do Mês" card beside it lists. Both used to total the whole
 * month's category summary; once that card moved to the analysis (issue #43),
 * leaving this one on the summary would have put two different figures for
 * the same category side by side — this one counting rent merely booked for
 * later in the month as spent.
 */
export default function CategoryBars() {
  const { month } = currentMonthRange()
  const analysisQuery = useMonthlyAnalysis(month as YearMonth)

  // Already ordered heaviest first by the backend, and named from the user's
  // own catalog.
  const expenses = (analysisQuery.data?.expenseComposition ?? []).slice(0, 6)

  const maxTotal = expenses[0]?.amount || 1

  return (
    <Card>
      <CardHeader className="pb-2">
        <CardTitle className="flex items-center gap-2 text-sm">
          <PieChart className="size-4 text-primary" aria-hidden />
          Despesas por Categoria
        </CardTitle>
      </CardHeader>
      <CardContent>
        {expenses.length === 0 ? (
          <EmptyState icon={PieChart} message="Sem despesas categorizadas neste período." />
        ) : (
          <div className="space-y-3">
            {expenses.map((cat, i) => (
              <div key={cat.categoryId}>
                <div className="mb-1 flex justify-between text-xs">
                  <span>{cat.categoryName}</span>
                  <span className="font-medium tabular-nums">{formatBRL(cat.amount)}</span>
                </div>
                <div className="h-2 overflow-hidden rounded-full bg-muted">
                  <div
                    className="h-full rounded-full transition-[width] duration-500"
                    style={{
                      width: `${Math.min(100, (cat.amount / maxTotal) * 100)}%`,
                      background: categoricalPalette[i % categoricalPalette.length],
                    }}
                  />
                </div>
              </div>
            ))}
          </div>
        )}
      </CardContent>
    </Card>
  )
}
