import { useState } from 'react'
import { ExportPill } from '../../components/ExportPill'
import { useGlobalInsights } from '../../hooks/useGlobalInsights'
import { readSavedWindow, saveWindow, type InsightsWindow } from '../../lib/insights-rollup'
import { InsightsRollupCard } from '../Dashboard/InsightsRollupCard'

/** v12 — the numbers across all projects, on a page of their own. */
export function InsightsPage() {
  const [range, setRange] = useState<InsightsWindow>(readSavedWindow)
  const { insights, loading, error } = useGlobalInsights(range)
  return (
    <div className="flex-1 overflow-y-auto p-6">
      <div className="max-w-5xl mx-auto">
        <div className="mb-6 flex items-center justify-between gap-4">
          <h2 className="font-heading text-xl font-semibold">Insights</h2>
          <ExportPill scope={{ kind: 'global' }} label="Export" />
        </div>
        <InsightsRollupCard
          insights={insights}
          loading={loading}
          error={error}
          window={range}
          onWindowChange={(next) => {
            setRange(next)
            saveWindow(next)
          }}
        />
      </div>
    </div>
  )
}
