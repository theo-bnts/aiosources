import { useMemo, useState } from 'react'
import { ApiError } from '@/lib/api'
import { useUnsavedChanges } from '@/lib/unsaved-changes'
import type { NetworkSettings } from '@/features/administration/lib/network-types'
import { adminOverrideFor } from '@/features/administration/lib/network-routing'
import { useNetworkMutation } from '@/features/administration/lib/network-settings'
import {
  type MatrixKind,
  type SimpleScope,
  type RoutingScope,
  routingScopes,
  matrixTargets,
  type RoutingDraft,
  isRoutingScopeDirty,
  applyRoutingScope,
} from '@/features/administration/lib/routing-draft'

export function useRoutingDrafts(saved: NetworkSettings | undefined) {
  const [drafts, setDrafts] = useState<Partial<Record<RoutingScope, RoutingDraft>>>({})
  const [feedback, setFeedback] = useState<
    Partial<Record<RoutingScope, { error?: unknown; saved?: boolean }>>
  >({})
  const save = useNetworkMutation<{ scope: RoutingScope; settings: NetworkSettings }>({
    settings: (submitted) => submitted.settings,
    onSaved: (latest, submitted) => {
      setDrafts((previous) => {
        const next = { ...previous }
        delete next[submitted.scope]
        if (latest.revision === submitted.settings.revision + 1) {
          for (const scope of routingScopes) {
            const sibling = next[scope]
            if (sibling && sibling.base.revision === submitted.settings.revision) {
              next[scope] = { ...sibling, base: latest }
            }
          }
        }
        return next
      })
      setFeedback((current) => ({ ...current, [submitted.scope]: { saved: true } }))
    },
    onError: (error, submitted) => {
      setFeedback((current) => ({ ...current, [submitted.scope]: { error } }))
    },
  })

  const anyDirty = routingScopes.some((scope) => isRoutingScopeDirty(scope, drafts[scope]))
  useUnsavedChanges(anyDirty, 'network routing', save.isPending)

  function discardScope(scope: RoutingScope) {
    setDrafts((current) => {
      const next = { ...current }
      delete next[scope]
      return next
    })
    setFeedback((current) => ({ ...current, [scope]: undefined }))
  }

  function update(scope: RoutingScope, edit: (draft: RoutingDraft) => RoutingDraft) {
    if (!saved) return
    setDrafts((current) => {
      const draft = edit(current[scope] ?? { base: saved, overrides: {} })
      const next = { ...current, [scope]: draft }
      if (draft.base.revision === saved.revision && !isRoutingScopeDirty(scope, draft))
        delete next[scope]
      return next
    })
    setFeedback((current) => ({ ...current, [scope]: undefined }))
  }
  function setDefaultRoute(value: string) {
    update('default', (draft) => ({ ...draft, defaultRoute: value }))
  }
  function setSimpleRoute(scope: SimpleScope, target: string, value: string) {
    update(scope, (draft) => ({
      ...draft,
      overrides: editOverride(draft.overrides, target, value, draft.base.overrides[target]),
    }))
  }
  function setAdminMatrixRoute(target: string, value: string) {
    update('debrid', (draft) => ({
      ...draft,
      overrides: editOverride(draft.overrides, target, value, adminOverrideFor(draft.base, target)),
    }))
  }
  function setRoleMatrixRoute(role: 'trusted' | 'public', target: string, value: string) {
    update('debrid', (draft) => {
      const roleEdits = { ...draft.roleEdits }
      const edits = editOverride(
        roleEdits[role],
        target,
        value,
        draft.base.role_routing?.[role]?.[target],
      )
      if (Object.keys(edits).length) roleEdits[role] = edits
      else delete roleEdits[role]
      return { ...draft, roleEdits }
    })
  }
  function editUserRoutes(userID: string, targets: string[], value: string) {
    update('debrid', (draft) => {
      const userEdits = { ...draft.userEdits }
      let edits = userEdits[userID]
      for (const target of targets)
        edits = editOverride(edits, target, value, draft.base.user_routing?.[userID]?.[target])
      if (Object.keys(edits).length) userEdits[userID] = edits
      else delete userEdits[userID]
      return { ...draft, userEdits }
    })
  }
  function setUserMatrixRoute(userID: string, target: string, value: string) {
    editUserRoutes(userID, [target], value)
  }
  function clearUserMatrixRoutes(userID: string, kind?: MatrixKind) {
    const targets = kind
      ? matrixTargets(kind)
      : [...matrixTargets('api'), ...matrixTargets('downloads'), ...matrixTargets('stremio')]
    editUserRoutes(userID, targets, '')
  }
  function simpleValue(scope: SimpleScope, target: string) {
    const draft = drafts[scope]
    if (draft && target in draft.overrides) return draft.overrides[target]
    return saved?.overrides[target] ?? ''
  }

  function adminValue(target: string) {
    const draft = drafts.debrid
    if (draft && target in draft.overrides) return draft.overrides[target]
    return saved ? adminOverrideFor(saved, target) : ''
  }

  function roleValue(role: 'trusted' | 'public', target: string) {
    const edits = drafts.debrid?.roleEdits?.[role]
    if (edits && target in edits) return edits[target]
    return saved?.role_routing?.[role]?.[target] ?? ''
  }

  function userValue(userID: string, target: string) {
    const edits = drafts.debrid?.userEdits?.[userID]
    if (edits && target in edits) return edits[target]
    return saved?.user_routing?.[userID]?.[target] ?? ''
  }

  // Merged live preview snapshot so every "Inherit (...)" option updates immediately across cards.
  const previewSettings = useMemo<NetworkSettings | undefined>(() => {
    if (!saved) return undefined
    let current = saved
    for (const scope of routingScopes) {
      const draft = drafts[scope]
      if (!draft) continue
      current = applyRoutingScope(scope, { ...draft, base: current })
    }
    return current
  }, [saved, drafts])

  function scopeState(scope: RoutingScope) {
    const draft = drafts[scope]
    const dirty = isRoutingScopeDirty(scope, draft)
    const error = feedback[scope]?.error
    const conflict = Boolean(
      (dirty && draft && saved && draft.base.revision !== saved.revision) ||
      (error instanceof ApiError && error.status === 409),
    )
    const saving = save.isPending && save.variables?.scope === scope
    return { draft, dirty, error, conflict, saving, savedFlag: feedback[scope]?.saved }
  }

  function submitScope(scope: RoutingScope) {
    const { draft, dirty, conflict } = scopeState(scope)
    if (draft && dirty && !conflict && !save.isPending) {
      save.mutate({ scope, settings: applyRoutingScope(scope, draft) })
    }
  }

  return {
    previewSettings,
    scopeState,
    submitScope,
    discardScope,
    setDefaultRoute,
    setSimpleRoute,
    setAdminMatrixRoute,
    setRoleMatrixRoute,
    setUserMatrixRoute,
    clearUserMatrixRoutes,
    simpleValue,
    adminValue,
    roleValue,
    userValue,
    saving: save.isPending,
    defaultValue: drafts.default?.defaultRoute ?? saved?.default ?? 'system',
  }
}

function editOverride(
  current: Record<string, string> | undefined,
  target: string,
  value: string,
  base: string | undefined,
) {
  const edits = { ...current }
  if (value === (base ?? '')) delete edits[target]
  else edits[target] = value
  return edits
}
