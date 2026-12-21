import { QUERY_KEYS } from '@/lib/query-keys'
import { useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { api, isRevisionConflict, LIVE_REFRESH_INTERVAL, queryClient } from '@/lib/api'
import {
  catalogEntitiesKey,
  catalogIncludesTorrents,
  hasAnyCatalogEntity,
  mergeCatalogEntities,
  normalizeCatalogEntities,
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

type CatalogSettingsResponse = {
  policy: {
    revision: number
    sources?: string[]
    fields?: string[]
    catalog_entities?: CatalogEntities
  }
  fields: string[]
  sources: { id: string; name: string }[]
}

async function loadCatalogSettings(endpoint: string, signal?: AbortSignal) {
  const data = await api<CatalogSettingsResponse>(endpoint, { signal })
  // The API omits catalog_entities for basic torrents and fields when torrents are off.
  const { fields = [], catalog_entities = {} } = data.policy
  return { ...data, policy: { ...data.policy, fields, catalog_entities } }
}

type CatalogSettings = Awaited<ReturnType<typeof loadCatalogSettings>>
type Policy = CatalogSettings['policy']
type PolicyAudience = 'public' | 'trusted'

const policyMeta = {
  public: {
    title: 'Public shared catalog data',
    help: 'Applies to anonymous public catalog connections. Visitors can narrow these permissions. Credentials and announce URLs are never exported.',
    endpoint: '/public-catalog',
    idPrefix: 'public-catalog-allowed',
    queryKey: QUERY_KEYS.publicCatalogPolicy,
    configKey: QUERY_KEYS.publicConfig,
  },
  trusted: {
    title: 'Trusted shared catalog data',
    help: 'Applies to trusted-user catalog connections. Accounts can narrow these permissions. Credentials and announce URLs are never exported.',
    endpoint: '/trusted-catalog',
    idPrefix: 'trusted-catalog-allowed',
    queryKey: QUERY_KEYS.trustedCatalogPolicy,
    configKey: QUERY_KEYS.trustedConfig,
  },
} as const

const selectionKey = (values?: string[]) => [...(values ?? [])].sort().join('\n')
function changed(value: Policy, base: Policy) {
  return (
    selectionKey(value.sources) !== selectionKey(base.sources) ||
    (catalogIncludesTorrents(value.catalog_entities) &&
      selectionKey(value.fields) !== selectionKey(base.fields)) ||
    catalogEntitiesKey(value.catalog_entities) !== catalogEntitiesKey(base.catalog_entities)
  )
}

export function PublicCatalogSettings() {
  return <CatalogPolicySettings audience="public" />
}

export function TrustedCatalogSettings() {
  return <CatalogPolicySettings audience="trusted" />
}

function CatalogPolicySettings({ audience }: { audience: PolicyAudience }) {
  const meta = policyMeta[audience]
  const query = useQuery({
    queryKey: meta.queryKey,
    queryFn: ({ signal }) => loadCatalogSettings(meta.endpoint, signal),
    refetchInterval: LIVE_REFRESH_INTERVAL,
  })
  const [draft, setDraft] = useState<{ base: Policy; value: Policy }>()
  const current = draft?.value ?? query.data?.policy
  const currentFields = current?.fields ?? []
  const torrentsEnabled = catalogIncludesTorrents(current?.catalog_entities)
  const valid = Boolean(
    current &&
    hasAnyCatalogEntity(current.catalog_entities) &&
    (!torrentsEnabled || currentFields.length > 0),
  )
  const dirty = Boolean(draft && query.data && changed(draft.value, query.data.policy))
  const save = useMutation({
    mutationFn: async (value: Policy) => {
      const policy = {
        ...value,
        fields: catalogIncludesTorrents(value.catalog_entities) ? value.fields : [],
        catalog_entities: normalizeCatalogEntities(value.catalog_entities),
      }
      await api(meta.endpoint, { method: 'PUT', body: JSON.stringify(policy) })
      return { ...policy, revision: value.revision + 1 }
    },
    onMutate: () => queryClient.cancelQueries({ queryKey: meta.queryKey }),
    onSuccess: async (savedPolicy) => {
      await queryClient.cancelQueries({ queryKey: meta.queryKey })
      queryClient.setQueryData<CatalogSettings>(meta.queryKey, (current) =>
        current && current.policy.revision < savedPolicy.revision
          ? { ...current, policy: savedPolicy }
          : current,
      )
      setDraft(undefined)
      await queryClient.invalidateQueries({ queryKey: meta.queryKey })
      await queryClient.invalidateQueries({ queryKey: meta.configKey })
    },
    onError: () => {
      void queryClient.invalidateQueries({ queryKey: meta.queryKey })
    },
  })
  const review = useMutation({
    mutationFn: () => loadCatalogSettings(meta.endpoint),
    onSuccess: async (latest) => {
      await queryClient.cancelQueries({ queryKey: meta.queryKey })
      queryClient.setQueryData(meta.queryKey, latest)
      setDraft((draft) => {
        if (!draft) return undefined
        const catalog_entities = mergeCatalogEntities(
          draft.value.catalog_entities,
          draft.base.catalog_entities,
          latest.policy.catalog_entities,
        )
        const fields = !catalogIncludesTorrents(catalog_entities)
          ? []
          : selectionKey(draft.value.fields) !== selectionKey(draft.base.fields)
            ? draft.value.fields
            : latest.policy.fields.length
              ? latest.policy.fields
              : latest.fields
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
  useUnsavedChanges(dirty, meta.title, save.isPending)
  return (
    <Disclosure title={meta.title} help={meta.help}>
      <form
        className="space-y-5"
        aria-label={meta.title}
        onSubmit={(event) => {
          event.preventDefault()
          if (dirty && current && valid && !conflict && !busy) save.mutate(current)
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
                  id={`${meta.idPrefix}-sources`}
                  sources={query.data.sources}
                  value={current.sources ?? []}
                  onChange={(sources) => change({ sources })}
                />
                <CatalogDataControls
                  id={`${meta.idPrefix}-data`}
                  collapsible={false}
                  value={current.catalog_entities}
                  onChange={(catalog_entities) => {
                    const enableTorrents =
                      catalogIncludesTorrents(catalog_entities) && !currentFields.length
                    change({
                      catalog_entities,
                      fields: enableTorrents ? query.data!.fields : currentFields,
                    })
                  }}
                  publishedFields={
                    <CatalogPublishedFields
                      id={`${meta.idPrefix}-fields`}
                      value={currentFields.length ? currentFields : query.data.fields}
                      fields={query.data.fields}
                      onChange={(fields) => change({ fields })}
                    />
                  }
                />
              </fieldset>
              <ErrorNotice error={review.error} />
              <RevisionFormFooter
                conflict={conflict}
                conflictMessage={`${meta.title} was changed elsewhere. Review the latest settings before saving.`}
                reloadLabel="Load latest settings"
                reloading={review.isPending}
                onReload={() => review.mutate()}
                error={save.error}
                dirty={dirty && valid}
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
