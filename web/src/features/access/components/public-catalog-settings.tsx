import { QUERY_KEYS } from '@/lib/query-keys'
import { useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { api, isRevisionConflict, LIVE_REFRESH_INTERVAL, queryClient } from '@/lib/api'
import {
  catalogEntitiesKey,
  catalogEntityKeys,
  type CatalogEntities,
} from '@/features/connections/lib/catalog-types'
import { useUnsavedChanges } from '@/lib/unsaved-changes'
import {
  CatalogDataControls,
  CatalogPublishedFields,
} from '@/features/connections/components/catalog-data-controls'
import { SourceFilter } from '@/components/source-filter'
import { Disclosure } from '@/components/ui/disclosure'
import { ErrorNotice, Loading } from '@/components/common'
import { RevisionFormFooter } from '@/components/revision-form-footer'

type Policy = {
  revision: number
  sources?: string[]
  fields: string[]
  catalog_entities: CatalogEntities
}
type CatalogSettings = {
  policy: Policy
  fields: string[]
  sources: { id: string; name: string }[]
}
const selectionKey = (values?: string[]) => [...(values ?? [])].sort().join('\n')
function changed(value: Policy, base: Policy) {
  return (
    selectionKey(value.sources) !== selectionKey(base.sources) ||
    selectionKey(value.fields) !== selectionKey(base.fields) ||
    catalogEntitiesKey(value.catalog_entities) !== catalogEntitiesKey(base.catalog_entities)
  )
}

export function PublicCatalogSettings() {
  const query = useQuery({
    queryKey: QUERY_KEYS.publicCatalogPolicy,
    queryFn: ({ signal }) => api<CatalogSettings>('/public-catalog', { signal }),
    refetchInterval: LIVE_REFRESH_INTERVAL,
  })
  const [draft, setDraft] = useState<{ base: Policy; value: Policy }>()
  const current = draft?.value ?? query.data?.policy
  const dirty = Boolean(draft && query.data && changed(draft.value, query.data.policy))
  const save = useMutation({
    mutationFn: (value: Policy) =>
      api('/public-catalog', { method: 'PUT', body: JSON.stringify(value) }),
    onMutate: () => queryClient.cancelQueries({ queryKey: QUERY_KEYS.publicCatalogPolicy }),
    onSuccess: async (_result, submitted) => {
      await queryClient.cancelQueries({ queryKey: QUERY_KEYS.publicCatalogPolicy })
      queryClient.setQueryData<CatalogSettings>(QUERY_KEYS.publicCatalogPolicy, (current) =>
        current && current.policy.revision > submitted.revision
          ? current
          : current
            ? { ...current, policy: { ...submitted, revision: submitted.revision + 1 } }
            : current,
      )
      setDraft(undefined)
      await queryClient.invalidateQueries({ queryKey: QUERY_KEYS.publicCatalogPolicy })
      await queryClient.invalidateQueries({ queryKey: QUERY_KEYS.publicConfig })
    },
    onError: () => {
      void queryClient.invalidateQueries({ queryKey: QUERY_KEYS.publicCatalogPolicy })
    },
  })
  const review = useMutation({
    mutationFn: () => api<CatalogSettings>('/public-catalog'),
    onSuccess: async (latest) => {
      await queryClient.cancelQueries({ queryKey: QUERY_KEYS.publicCatalogPolicy })
      queryClient.setQueryData(QUERY_KEYS.publicCatalogPolicy, latest)
      setDraft((draft) => {
        if (!draft) return undefined
        const fields =
          selectionKey(draft.value.fields) !== selectionKey(draft.base.fields)
            ? draft.value.fields
            : latest.policy.fields
        const catalog_entities: CatalogEntities = Object.fromEntries(
          catalogEntityKeys.map((field) => [
            field,
            Boolean(draft.value.catalog_entities[field]) !==
            Boolean(draft.base.catalog_entities[field])
              ? draft.value.catalog_entities[field]
              : latest.policy.catalog_entities[field],
          ]),
        )
        catalog_entities.availability =
          Boolean(catalog_entities.availability) && fields.includes('info_hash')
        const value: Policy = {
          ...latest.policy,
          sources:
            selectionKey(draft.value.sources) !== selectionKey(draft.base.sources)
              ? draft.value.sources
              : latest.policy.sources,
          fields,
          catalog_entities,
        }
        return changed(value, latest.policy) ? { base: latest.policy, value } : undefined
      })
      save.reset()
    },
  })
  function change(value: Partial<Policy>) {
    setDraft((draft) => {
      const base = draft?.base ?? query.data!.policy
      const next = { ...(draft?.value ?? query.data!.policy), ...value }
      if (
        query.data &&
        next.revision === query.data.policy.revision &&
        !changed(next, query.data.policy)
      ) {
        return undefined
      }
      return { base, value: next }
    })
    save.reset()
    review.reset()
  }
  const busy = save.isPending || review.isPending
  const conflict = Boolean(
    draft && isRevisionConflict(draft.value.revision, query.data?.policy.revision, save.error),
  )
  useUnsavedChanges(dirty, 'Shared catalog data', save.isPending)
  return (
    <Disclosure
      title="Shared catalog data"
      help="Applies to public and trusted-user catalog connections. Recipients can narrow these permissions. Credentials and announce URLs are never exported."
    >
      <form
        className="space-y-5"
        aria-label="Shared catalog data"
        onSubmit={(event) => {
          event.preventDefault()
          if (dirty && current && !conflict && !busy) save.mutate(current)
        }}
      >
        <ErrorNotice error={query.error} retry={() => void query.refetch()} />
        {query.isPending ? (
          <Loading />
        ) : (
          current &&
          query.data && (
            <>
              <fieldset disabled={busy} className="min-w-0 space-y-5">
                <SourceFilter
                  id="public-catalog-allowed-sources"
                  sources={query.data.sources}
                  value={current.sources ?? []}
                  onChange={(sources) => change({ sources })}
                />
                <CatalogDataControls
                  id="public-catalog-allowed-data"
                  collapsible={false}
                  value={current.catalog_entities}
                  onChange={(catalog_entities) => change({ catalog_entities })}
                  allowAvailability={current.fields.includes('info_hash')}
                  publishedFields={
                    <CatalogPublishedFields
                      id="public-catalog-allowed-fields"
                      value={current.fields}
                      fields={query.data.fields}
                      onChange={(fields) =>
                        change({
                          fields,
                          catalog_entities: {
                            ...current.catalog_entities,
                            availability:
                              current.catalog_entities.availability && fields.includes('info_hash'),
                          },
                        })
                      }
                    />
                  }
                />
              </fieldset>
              <ErrorNotice error={review.error} />
              <RevisionFormFooter
                conflict={conflict}
                conflictMessage="Shared catalog data was changed elsewhere. Review the latest settings before saving."
                reloadLabel="Load latest settings"
                reloading={review.isPending}
                onReload={() => review.mutate()}
                error={save.error}
                dirty={dirty}
                saving={save.isPending}
                saved={save.isSuccess}
                busy={busy}
                showStatusAlways={false}
              />
            </>
          )
        )}
      </form>
    </Disclosure>
  )
}
