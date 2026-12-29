import { useState } from 'react'
import { readSavedWindow, saveWindow, type InsightsWindow } from '../lib/insights-rollup'
import { useGlobalInsights } from './useGlobalInsights'

/** The numbers across all projects over the period the user last chose. */
export function useSavedInsights() {
  const [window, setWindow] = useState<InsightsWindow>(readSavedWindow)
  const { insights, loading, error } = useGlobalInsights(window)
  const onWindowChange = (next: InsightsWindow): void => {
    setWindow(next)
    saveWindow(next)
  }
  return { insights, loading, error, window, onWindowChange }
}
