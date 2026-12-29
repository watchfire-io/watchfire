import { useSavedInsights } from '../../hooks/useSavedInsights'
import { InsightsRollupCard } from '../Dashboard/InsightsRollupCard'

/** Every number across all projects. */
export function InsightsPage() {
  return (
    <div className="flex-1 min-w-0 overflow-y-auto px-6 pb-8">
      <div className="max-w-6xl mx-auto">
        <InsightsRollupCard {...useSavedInsights()} full />
      </div>
    </div>
  )
}
