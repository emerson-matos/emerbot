import { format, parseISO } from 'date-fns'
import { ptBR } from 'date-fns/locale'
import { CalendarX } from 'lucide-react'
import { formatBRL } from '@/lib/format'
import { currentMonthKey } from '@/lib/entries'
import KpiCard, { KpiCardContent } from '@/components/KpiCard'
import { useMonthlyAnalysis } from '@/hooks/useMonthlyAnalysis'
import type { YearMonth } from '@/api/types'

/**
 * The worst recent month, chosen by the backend (`analysis.worstMonth`).
 *
 * The card used to rank the last three months here, the current one included —
 * and a month in progress has every bill booked and only part of its sales, so
 * for most of its first weeks it "lost" to every closed month (ADR-018). Only
 * closed months compete now.
 */
export default function WorstMonth() {
  const analysisQuery = useMonthlyAnalysis(currentMonthKey() as YearMonth)
  const worstMonth = analysisQuery.data?.worstMonth ?? null

  return (
    <KpiCard
      tone="negative"
      isLoading={analysisQuery.isLoading}
      isError={analysisQuery.isError}
      errorMessage="Erro ao carregar meses anteriores"
      className="min-h-26"
    >
      <KpiCardContent icon={CalendarX} tone="negative">
        <p className="text-xs font-medium tracking-wide text-muted-foreground uppercase">Pior Mês</p>
        {worstMonth ? (
          <>
            <p className="mt-1 text-2xl font-semibold text-destructive tabular-nums">
              {formatBRL(worstMonth.balance)}
            </p>
            <p className="mt-1 text-xs text-muted-foreground capitalize">{format(parseISO(`${worstMonth.month}-01`), 'MMMM', { locale: ptBR })}</p>
          </>
        ) : (
          <p className="mt-1 text-xs text-muted-foreground">sem dados por enquanto</p>
        )}
      </KpiCardContent>
    </KpiCard>
  )
}
