import { InfoTip } from '@/components/ui/info-tip'
import { useViewSearchParams } from '@/lib/use-view-search-params'
import { resetListView } from '@/lib/list-view'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { ClearFiltersButton, ResultCount } from '@/components/common'
import { FilterSelect } from '@/components/filter-select'
import { selectionMatches } from '@/lib/filter-values'
import { compareListLabels, matchesListQuery } from '@/lib/list-view'

const directories = {
  source: ['Source', 'sources'],
  remote: ['Remote catalog', 'remote catalogs'],
  access: ['Access', 'access keys'],
  share: ['Share', 'shares'],
  proxy: ['Proxy', 'proxies'],
  secret: ['Secret', 'secrets'],
} as const

export function useListFilters() {
  const [search, setSearch] = useViewSearchParams()
  return {
    query: search.get('q') ?? '',
    state: search.get('state') ?? '',
    selection: search.get('selection') ?? '',
    matchesItem: (id: string, ...names: (string | undefined)[]) =>
      selectionMatches(search.get('selection') ?? '', id) &&
      matchesListQuery(search.get('q') ?? '', ...names),
    matchesState: (...states: string[]) =>
      states.some((state) => selectionMatches(search.get('state') ?? '', state)),
    change(key: 'q' | 'state' | 'selection', value: string) {
      const next = resetListView(search)
      if (key === 'selection') next.delete('q')
      value ? next.set(key, value) : next.delete(key)
      setSearch(next, { replace: true, flushSync: true, preventScrollReset: true })
    },
    clear() {
      setSearch(resetListView(search, ['q', 'state', 'selection']), {
        replace: true,
        flushSync: true,
        preventScrollReset: true,
      })
    },
  }
}

export function ListFilters({
  kind = 'source',
  filters,
  states = [],
  count,
  total,
  entries,
}: {
  kind?: keyof typeof directories
  filters: ReturnType<typeof useListFilters>
  states?: readonly { value: string; label: string }[]
  count: number
  total: number
  entries?: readonly { id: string; name?: string }[]
}) {
  const [entityLabel, resultLabel] = directories[kind]
  return (
    <section className="filter-panel space-y-3" aria-label={`${entityLabel} filters`}>
      <div className="flex flex-wrap items-end gap-3">
        <div
          className={entries ? 'field filter-field' : 'field min-w-0 w-full sm:max-w-md sm:flex-1'}
        >
          <Label htmlFor={`${kind}-query`}>{entries ? entityLabel : 'Find a secret'}</Label>
          {entries ? (
            <FilterSelect
              id={`${kind}-query`}
              label={entityLabel}
              allLabel={`All ${resultLabel}`}
              options={entries
                .map((entry) => ({ value: entry.id, label: entry.name || entry.id }))
                .sort(compareListLabels)}
              value={filters.selection}
              onChange={(value) => filters.change('selection', value)}
            />
          ) : (
            <Input
              id={`${kind}-query`}
              type="search"
              value={filters.query}
              onChange={(event) => filters.change('q', event.target.value)}
              placeholder="Reference name"
            />
          )}
        </div>
        {states.length > 0 && (
          <div className="field filter-field">
            <Label htmlFor={`${kind}-state`}>Status</Label>
            <FilterSelect
              id={`${kind}-state`}
              label="Status"
              allLabel="All statuses"
              value={filters.state}
              onChange={(value) => filters.change('state', value)}
              options={[...states]}
            />
          </div>
        )}
        <ClearFiltersButton
          active={Boolean(filters.query || filters.selection || (states.length && filters.state))}
          onClear={filters.clear}
        />
      </div>
      {entries && filters.query && (
        <div className="flex min-w-0 items-center gap-1.5 text-sm">
          <span className="break-words">Matching “{filters.query}”</span>
          <InfoTip label="Active text filter">
            Choose {entityLabel.toLowerCase()} or clear filters to replace this saved text filter.
          </InfoTip>
        </div>
      )}
      <ResultCount total={total} shown={count} label={resultLabel} />
    </section>
  )
}
