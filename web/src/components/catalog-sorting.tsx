import { useEffect, useState } from 'react'
import { useBrowserPreferences } from '@/lib/browser-preferences'
import { useViewSearchParams } from '@/lib/detail-navigation'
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
  const { automaticSeeders } = useBrowserPreferences()
  const [search, setSearch] = useViewSearchParams()
  const [wasAutomatic, setWasAutomatic] = useState(automaticSeeders)
  const [approved, setApproved] = useState<string | null>(null)
  const [pending, setPending] = useState<{ rules: SortRule[]; scope: string } | null>(null)
  const active = bySeeders(sorting)
  const skipSeeders = !automaticSeeders && !(active && approved === scope)
  // A URL can restore a sort, but never permission to contact trackers.
  const needsApproval = active && skipSeeders && Boolean(scope)
  const turningOff = wasAutomatic && !automaticSeeders && active

  function removeSeederSort() {
    const next = new URLSearchParams(search)
    const remaining = sorting.filter((rule) => rule.field !== 'seeders')
    if (remaining.length) next.set('sorting', JSON.stringify(remaining))
    else next.delete('sorting')
    next.delete('offset')
    setSearch(next, { replace: true, preventScrollReset: true })
  }

  // Turning checks off also stops an existing sort without opening a second
  // dialog over Interface preferences.
  useEffect(() => {
    if (turningOff) removeSeederSort()
    else setWasAutomatic(automaticSeeders)
  }, [turningOff, automaticSeeders])

  useEffect(() => {
    if (automaticSeeders || !active || approved !== scope) setApproved(null)
  }, [automaticSeeders, active, approved, scope])

  function change(rules: SortRule[], nextScope = scope) {
    if (nextScope && !automaticSeeders && bySeeders(rules) && approved !== nextScope) {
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
      open={pending !== null || (needsApproval && !turningOff)}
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
          <AlertDialogCancel>Cancel</AlertDialogCancel>
          <Button type="button" onClick={confirm}>
            Check and sort
          </Button>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
  return { skipSeeders, needsApproval, change, confirmation }
}
