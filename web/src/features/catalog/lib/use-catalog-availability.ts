import { useEffect, useMemo, useRef, useState } from 'react'
import { queryClient } from '@/lib/api'
import { catalogStreamNDJSON, type PublicSearchAccess } from '@/features/catalog/lib/public-search'
import {
  applyAvailabilityOverrides,
  finalizeCheckingOverrides,
  finalizeCheckingSeederOverrides,
  finalizeReleasePageChecking,
  findCheckingAvailabilityItems,
  mergeAvailabilityOverrides,
  mergeSeederOverrides,
  patchReleasePageAvailability,
  patchReleasePageSeeders,
  type AvailabilityOverrides,
  type SeederOverrides,
} from '@/features/catalog/lib/catalog-availability'
import type {
  CatalogAvailabilityUpdate,
  CatalogRelease,
  CatalogSelection,
} from '@/features/catalog/lib/catalog-search-types'
import type { Page } from '@/lib/types'

const emptyOverrides: AvailabilityOverrides = new Map()
const emptySeederOverrides: SeederOverrides = new Map()
const noServiceErrors: Record<string, string> = {}

export function useCatalogAvailabilityStream({
  workID,
  queryKey,
  items,
  selection,
  responseSeconds,
  skipSeeders,
  visitor,
  isPlaceholderData = false,
}: {
  workID: string
  queryKey: readonly unknown[]
  items: CatalogRelease[] | null | undefined
  selection?: CatalogSelection
  responseSeconds?: number
  skipSeeders: boolean
  visitor: PublicSearchAccess | null
  isPlaceholderData?: boolean
}): { items: CatalogRelease[]; serviceErrors: Record<string, string> } {
  const viewKey = useMemo(
    () => JSON.stringify([workID, queryKey, visitor?.scope ?? 'admin']),
    [workID, queryKey, visitor?.scope],
  )
  const [overrideState, setOverrideState] = useState<{
    key: string
    map: AvailabilityOverrides
    seeders: SeederOverrides
  }>(() => ({ key: viewKey, map: new Map(), seeders: new Map() }))
  const [failures, setFailures] = useState({ key: viewKey, codes: noServiceErrors })
  const effectiveOverrides = overrideState.key === viewKey ? overrideState.map : emptyOverrides
  const effectiveSeeders =
    overrideState.key === viewKey ? overrideState.seeders : emptySeederOverrides
  const resolvedItems = useMemo(
    () => applyAvailabilityOverrides(items, effectiveOverrides, effectiveSeeders),
    [items, effectiveOverrides, effectiveSeeders],
  )

  const activeRef = useRef<{
    key: string
    occurrences: Set<string>
    controller: AbortController
  } | null>(null)
  const itemsRef = useRef(items)
  itemsRef.current = items
  const queryKeyRef = useRef(queryKey)
  queryKeyRef.current = queryKey
  const visitorRef = useRef(visitor)
  visitorRef.current = visitor
  const selectionRef = useRef(selection)
  selectionRef.current = selection
  const responseSecondsRef = useRef(responseSeconds)
  responseSecondsRef.current = responseSeconds

  useEffect(() => {
    const abortActive = () => {
      activeRef.current?.controller.abort()
      activeRef.current = null
    }
    window.addEventListener('session-expired', abortActive)
    return () => {
      window.removeEventListener('session-expired', abortActive)
      abortActive()
    }
  }, [viewKey])

  useEffect(() => {
    if (!workID || isPlaceholderData) return
    const pending = findCheckingAvailabilityItems(resolvedItems)
    if (!pending.length) return
    const active = activeRef.current
    if (
      active &&
      active.key === viewKey &&
      pending.every((item) => active.occurrences.has(item.occurrence_id))
    ) {
      return
    }
    active?.controller.abort()
    const controller = new AbortController()
    const requested = new Set(pending.map((item) => item.occurrence_id))
    activeRef.current = { key: viewKey, occurrences: requested, controller }
    const currentSelection = selectionRef.current
    const payload = {
      ...(currentSelection?.season !== undefined ? { season: currentSelection.season } : {}),
      ...(currentSelection?.episode !== undefined ? { episode: currentSelection.episode } : {}),
      ...(responseSecondsRef.current ? { response_seconds: responseSecondsRef.current } : {}),
      ...(skipSeeders ? { skip_seeders: true } : {}),
      items: pending,
    }
    void catalogStreamNDJSON<CatalogAvailabilityUpdate>(
      `/catalog/${encodeURIComponent(workID)}/availability`,
      visitorRef.current,
      {
        method: 'POST',
        signal: controller.signal,
        body: JSON.stringify(payload),
      },
      (message) => {
        if (controller.signal.aborted) return
        const updates = message.updates
        const seederUpdates = message.seeder_updates
        if (message.done) {
          setFailures({ key: viewKey, codes: message.service_errors ?? noServiceErrors })
        }
        if (!updates?.length && !seederUpdates?.length) return
        setOverrideState((prev) => ({
          key: viewKey,
          map: updates?.length
            ? mergeAvailabilityOverrides(prev.key === viewKey ? prev.map : new Map(), updates)
            : prev.key === viewKey
              ? prev.map
              : new Map(),
          seeders: seederUpdates?.length
            ? mergeSeederOverrides(prev.key === viewKey ? prev.seeders : new Map(), seederUpdates)
            : prev.key === viewKey
              ? prev.seeders
              : new Map(),
        }))
        queryClient.setQueryData<Page<CatalogRelease>>(queryKeyRef.current, (current) => {
          let next = current
          if (updates?.length) next = patchReleasePageAvailability(next, updates)
          if (seederUpdates?.length) next = patchReleasePageSeeders(next, seederUpdates)
          return next
        })
      },
    )
      .then(
        () => true,
        () => false,
      )
      .then((completed) => {
        if (activeRef.current?.controller === controller) {
          activeRef.current = null
        }
        if (controller.signal.aborted) return
        // What an interrupted stream did not answer is unknown for this page only:
        // the next refresh of the list asks again.
        if (completed)
          setOverrideState((prev) => ({
            key: viewKey,
            map: finalizeCheckingOverrides(
              itemsRef.current,
              requested,
              prev.key === viewKey ? prev.map : new Map(),
            ),
            seeders: finalizeCheckingSeederOverrides(
              itemsRef.current,
              requested,
              prev.key === viewKey ? prev.seeders : new Map(),
            ),
          }))
        queryClient.setQueryData<Page<CatalogRelease>>(queryKeyRef.current, (current) =>
          finalizeReleasePageChecking(current, requested),
        )
      })
  }, [workID, viewKey, resolvedItems, isPlaceholderData, skipSeeders])

  return {
    items: resolvedItems,
    serviceErrors: failures.key === viewKey ? failures.codes : noServiceErrors,
  }
}
