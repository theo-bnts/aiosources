import { ArrowLeftIcon } from '@phosphor-icons/react'
import { useEffect, useState } from 'react'
import { useAIOSourcesControls } from '@/features/metadata/lib/use-controls'
import { usePublicSearch } from '@/features/catalog/lib/public-search'
import { useViewSearchParams } from '@/lib/use-view-search-params'
import type { SortRule } from '@/lib/result-preferences'
import {
  AlertDialog,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'

function bySeeders(rules: SortRule[]) {
  return rules.some((rule) => rule.field === 'seeders')
}

export function useCatalogSorting(
  sorting: SortRule[],
  scope: string,
  apply: (rules: SortRule[]) => void,
) {
  const visitor = usePublicSearch()
  const controls = useAIOSourcesControls({ enabled: !visitor })
  const loading = !visitor && controls.isPending
  const allowed = visitor ? Boolean(visitor.info.seeders_enabled) : true
  const automatic =
    allowed && Boolean(visitor ? visitor.info.auto_seeders : controls.data?.config.auto_seeders)
  const [search, setSearch] = useViewSearchParams()
  const [approved, setApproved] = useState<string | null>(null)
  const [pending, setPending] = useState<{ rules: SortRule[]; scope: string } | null>(null)
  const active = bySeeders(sorting)
  // Only an explicit confirmation for this search may override the instance default.
  const confirmed = allowed && !automatic && active && approved === scope
  const skipSeeders = !automatic && !confirmed
  const needsApproval = allowed && !loading && active && skipSeeders && Boolean(scope)
  const blocked = loading || (active && !allowed) || needsApproval

  function removeSeederSort() {
    const next = new URLSearchParams(search)
    const remaining = sorting.filter((rule) => rule.field !== 'seeders')
    if (remaining.length) next.set('sorting', JSON.stringify(remaining))
    else next.delete('sorting')
    next.delete('offset')
    setSearch(next, { replace: true, preventScrollReset: true })
  }

  // A bookmarked sort cannot restore permission or consent.
  useEffect(() => {
    if (!allowed && active) removeSeederSort()
    if (!allowed || automatic) setPending(null)
    if (!allowed || automatic || !active || approved !== scope) setApproved(null)
    // Permission and consent decide; editing the other sorting rules does not.
    // oxlint-disable-next-line react/exhaustive-deps
  }, [allowed, automatic, active, approved, scope])

  function change(rules: SortRule[], nextScope = scope) {
    if (nextScope && !automatic && bySeeders(rules) && approved !== nextScope) {
      setPending({ rules, scope: nextScope })
    } else {
      apply(rules)
    }
  }

  function cancel() {
    setPending(null)
    if (needsApproval) removeSeederSort()
  }

  function confirm() {
    setApproved(pending?.scope ?? scope)
    setPending(null)
    if (pending) apply(pending.rules)
  }

  const confirmation = (
    <AlertDialog
      open={allowed && (pending !== null || needsApproval)}
      onOpenChange={(open) => {
        if (!open) cancel()
      }}
    >
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>Check seeders for this search?</AlertDialogTitle>
          <AlertDialogDescription>
            Sorting by seeders may contact trackers and take longer. Automatic checks will stay off
            for other searches.
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>
            <ArrowLeftIcon aria-hidden="true" />
            Back
          </AlertDialogCancel>
          <Button type="button" onClick={confirm}>
            Check and sort
          </Button>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
  return { allowed: allowed && !loading, skipSeeders, confirmed, blocked, change, confirmation }
}
