import { CalendarClock, Check } from 'lucide-react'
import { formatBRL } from '@/lib/format'
import { todayISO } from '@/lib/entries'
import KpiCard, { KpiCardContent, KpiCardActions, toneVar } from '@/components/KpiCard'
import { Button } from '@/components/ui/button'
import MarkPaidDialog from '@/components/payments/MarkPaidDialog'
import { useEntries, useMarkPaidMutation } from '../api/queries'
import { sumReais } from '@/lib/money'

export default function ToPayToday() {
  const today = todayISO()

  const entriesQuery = useEntries(today, today)
  const markPaid = useMarkPaidMutation()

  // The one card on this page that still reads the entries list, on purpose:
  // it is a task list as much as a total — the Pagar button settles these very
  // entries — so the total has to be the sum of the rows it acts on, not a
  // second figure that could disagree with them. The rule matches the digest's
  // (notifications.DueToday): pending expenses whose effective date is today,
  // which is the basis GET /entries?from&to ranges over.
  const entries = entriesQuery.data?.entries ?? []
  const pendingToday = entries.filter(e => e.Type === 'expense' && e.PaymentStatus === 'pending')
  const payableToday = sumReais(pendingToday.map(e => e.Amount))

  // One question for the whole batch: quitting the day's bills one by one is
  // exactly what this button exists to avoid, so asking the form of payment per
  // entry would give the field back the cost the button removed. Somebody who
  // paid one of them differently fixes that one on the edit page.
  const payAllToday = (method: string) => {
    pendingToday.forEach(entry => markPaid.mutate({ entry, method }))
  }

  return (
    <KpiCard
      tone="warning"
      isLoading={entriesQuery.isLoading}
      isError={entriesQuery.isError}
      errorMessage="Erro ao carregar vencimentos de hoje"
      className="min-h-39"
    >
      <KpiCardContent icon={CalendarClock} tone="warning">
        <p className="text-xs font-medium tracking-wide text-muted-foreground uppercase">A Pagar Hoje</p>
        <p className="mt-1 text-2xl font-semibold tabular-nums" style={{ color: toneVar.warning }}>
          {formatBRL(payableToday)}
        </p>
        <p className="mt-1 text-xs text-muted-foreground">Vencimentos de hoje</p>
      </KpiCardContent>
      <KpiCardActions>
        {pendingToday.length > 0 && (
          <MarkPaidDialog
            isIncome={false}
            title="Marcar todos como pagos?"
            description={`${pendingToday.length} ${pendingToday.length === 1 ? 'conta' : 'contas'} de hoje, ${formatBRL(payableToday)} no total.`}
            confirmLabel="Confirmar"
            onConfirm={payAllToday}
            trigger={
              <Button
                variant="outline"
                size="sm"
                className="w-full border-warning text-warning hover:bg-warning/10"
                disabled={markPaid.isPending}
              >
                <Check className="size-3.5" /> Pagar
              </Button>
            }
          />
        )}
      </KpiCardActions>
    </KpiCard>
  )
}
