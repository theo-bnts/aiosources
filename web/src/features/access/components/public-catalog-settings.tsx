import { QUERY_KEYS } from '@/lib/query-keys'
import { useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { api, isRevisionConflict, LIVE_REFRESH_INTERVAL, queryClient } from '@/lib/api'
import {
  catalogEntitiesKey,
  catalogEntityKeys,
  catalogIncludesTorrents,
  hasAnyCatalogEntity,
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

type Policy = {
  revision: number
  sources?: string[]
  fields?: string[]
  catalog_entities: CatalogEntities
}
type CatalogSettings = {
  policy: Policy
  fields: string[]
  sources: { id: string; name: string }[]
}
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
    selectionKey(value.fields) !== selectionKey(base.fields) ||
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
    queryFn: async ({ signal }) => {
      const data = await api<CatalogSettings>(meta.endpoint, { signal })
      return { ...data, policy: { ...data.policy, fields: data.policy.fields ?? [] } }
    },
    refetchInterval: LIVE_REFRESH_INTERVAL,
  })
  const [draft, setDraft] = useState<{ base: Policy; value: Policy }>()
  const current = draft?.value ?? query.data?.policy
  const currentFields = current?.fields ?? []
  const torrentsEnabled = current ? catalogIncludesTorrents(current.catalog_entities) : true
  const valid = Boolean(
    current &&
    hasAnyCatalogEntity(current.catalog_entities) &&
    (!torrentsEnabled || currentFields.length > 0),
  )
  const dirty = Boolean(draft && query.data && changed(draft.value, query.data.policy))
  const save = useMutation({
    mutationFn: (value: Policy) => {
      const normalized = normalizeCatalogEntities(value.catalog_entities)
      return api(meta.endpoint, {
        method: 'PUT',
        body: JSON.stringify({
          ...value,
          fields: catalogIncludesTorrents(normalized) ? (value.fields ?? []) : [],
          catalog_entities: normalized,
        }),
      })
    },
    onMutate: () => queryClient.cancelQueries({ queryKey: meta.queryKey }),
    onSuccess: async (_result, submitted) => {
      const normalized = normalizeCatalogEntities(submitted.catalog_entities)
      const savedPolicy: Policy = {
        ...submitted,
        revision: submitted.revision + 1,
        fields: catalogIncludesTorrents(normalized) ? (submitted.fields ?? []) : [],
        catalog_entities: normalized,
      }
      await queryClient.cancelQueries({ queryKey: meta.queryKey })
      queryClient.setQueryData<CatalogSettings>(meta.queryKey, (current) =>
        current && current.policy.revision > submitted.revision
          ? current
          : current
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
    mutationFn: async () => {
      const data = await api<CatalogSettings>(meta.endpoint)
      return { ...data, policy: { ...data.policy, fields: data.policy.fields ?? [] } }
    },
    onSuccess: async (latest) => {
      await queryClient.cancelQueries({ queryKey: meta.queryKey })
      queryClient.setQueryData(meta.queryKey, latest)
      setDraft((draft) => {
        if (!draft) return undefined
        const torrents =
          catalogIncludesTorrents(draft.value.catalog_entities) !==
          catalogIncludesTorrents(draft.base.catalog_entities)
            ? catalogIncludesTorrents(draft.value.catalog_entities)
            : catalogIncludesTorrents(latest.policy.catalog_entities)
        const availability_services =
          selectionKey(draft.value.catalog_entities.availability_services) !==
          selectionKey(draft.base.catalog_entities.availability_services)
            ? draft.value.catalog_entities.availability_services
            : latest.policy.catalog_entities.availability_services
        const catalog_entities = normalizeCatalogEntities({
          ...Object.fromEntries(
            catalogEntityKeys.map((field) => [
              field,
              Boolean(draft.value.catalog_entities[field]) !==
              Boolean(draft.base.catalog_entities[field])
                ? draft.value.catalog_entities[field]
                : latest.policy.catalog_entities[field],
            ]),
          ),
          ...(torrents ? {} : { torrents: false }),
          availability_services,
        })
        const fields = !torrents
          ? []
          : selectionKey(draft.value.fields) !== selectionKey(draft.base.fields)
            ? (draft.value.fields ?? [])
            : latest.policy.fields?.length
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
                    const nextTorrents = catalogIncludesTorrents(catalog_entities)
                    const nextFields = !nextTorrents
                      ? []
                      : currentFields.length
                        ? currentFields
                        : query.data!.fields
                    change({ catalog_entities, fields: nextFields })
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
