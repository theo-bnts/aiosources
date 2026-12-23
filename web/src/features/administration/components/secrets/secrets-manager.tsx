import { InfoTip } from '@/components/ui/info-tip'
import { ArrowClockwiseIcon, KeyIcon, PlusIcon, TrashIcon } from '@phosphor-icons/react'
import {
  ResultCount,
  ConfirmAction,
  Empty,
  ErrorNotice,
  Loading,
  PageHeader,
} from '@/components/common'
import { ListFilters, useListFilters } from '@/components/list-filters'
import { compareListNames, matchesListQuery } from '@/lib/list-view'
import { useNotification } from '@/lib/notifications'
import { useState } from 'react'
import { useMutation } from '@tanstack/react-query'

import { newSecretReference } from '@/features/administration/lib/secret-reference'
import { fetchLatestSecret } from '@/features/administration/lib/secret-vault'
import { api, ApiError, queryClient } from '@/lib/api'
import { useDate } from '@/lib/format'
import { QUERY_KEYS } from '@/lib/query-keys'
import { useSecrets } from '@/lib/use-shared-queries'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { FormStatus } from '@/components/form-status'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogFooter,
} from '@/components/ui/dialog'
import {
  Table,
  TableHeader,
  TableRow,
  TableHead,
  TableBody,
  TableCell,
} from '@/components/ui/table'

export function SecretsManager({ embedded = false }: { embedded?: boolean }) {
  const filters = useListFilters()
  const date = useDate()
  const secrets = useSecrets()
  const items = [...(secrets.data?.items ?? [])].sort(compareListNames)
  const visible = items.filter((secret) => matchesListQuery(filters.query, secret.name))
  const filtered = Boolean(filters.query)
  const [editing, setEditing] = useState<{
    name: string
    rotate: boolean
    revision: number
  } | null>(null)
  const [name, setName] = useState('')
  const [value, setValue] = useState('')
  const notify = useNotification()
  const save = useMutation({
    gcTime: 0,
    mutationFn: async () => {
      await api<void>(`/secrets/${encodeURIComponent(name)}`, {
        method: 'PUT',
        body: JSON.stringify({ value, revision: editing?.revision ?? 0 }),
      })
    },
    onSuccess: async () => {
      notify(
        editing?.rotate ? `The value of “${name}” was replaced.` : `Secret “${name}” was created.`,
      )
      setValue('')
      setEditing(null)
      await queryClient.invalidateQueries({ queryKey: QUERY_KEYS.secrets })
    },
    onError: (error) => {
      if (error instanceof ApiError && error.status === 409)
        void queryClient.invalidateQueries({ queryKey: QUERY_KEYS.secrets })
    },
  })
  const review = useMutation({
    mutationFn: (secretName: string) =>
      fetchLatestSecret(
        secretName,
        'This secret no longer exists. Create a new reference instead.',
      ),
    onSuccess: (selected) => {
      setEditing((current) =>
        current?.rotate && current.name === selected.name
          ? { ...current, revision: selected.revision }
          : current,
      )
      save.reset()
    },
  })
  const busy = save.isPending || review.isPending
  function openSecret(secretName = '') {
    const reference = secretName || newSecretReference('secret')
    setName(reference)
    setValue('')
    save.reset()
    review.reset()
    setEditing({
      name: reference,
      rotate: Boolean(secretName),
      revision: secrets.data?.items?.find((secret) => secret.name === secretName)?.revision ?? 0,
    })
  }
  return (
    <div className={embedded ? 'space-y-5' : 'page'}>
      <PageHeader
        title="Secrets"
        actions={
          <Button onClick={() => openSecret()}>
            <PlusIcon aria-hidden="true" />
            Create secret
          </Button>
        }
      />
      <ErrorNotice error={secrets.error} retry={() => void secrets.refetch()} />
      {secrets.data &&
        (items.length || filtered ? (
          <ListFilters
            kind="secret"
            filters={filters}
            count={visible.length}
            total={items.length}
          />
        ) : (
          <ResultCount total={0} label="secrets" />
        ))}
      {secrets.isPending ? (
        <Loading />
      ) : visible.length ? (
        <div className="table-frame">
          <Table stacked>
            <TableHeader>
              <TableRow>
                <TableHead>
                  <span className="inline-flex items-center gap-1.5">
                    Reference
                    <InfoTip label="Using references">
                      <p>
                        Reference stored names in <code className="mono">auth.secret_ref</code>,{' '}
                        <code className="mono">auth.username_ref</code>,{' '}
                        <code className="mono">auth.password_ref</code> or{' '}
                        <code className="mono">http.secret_headers</code>. Keep secret values out of
                        JSON definitions.
                      </p>
                    </InfoTip>
                  </span>
                </TableHead>
                <TableHead>Last updated</TableHead>
                <TableHead>Actions</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {visible.map((secret) => (
                <TableRow key={secret.name}>
                  <TableCell className="min-w-52 max-w-xl wrap-anywhere whitespace-normal font-mono text-xs">
                    {secret.name}
                  </TableCell>
                  <TableCell label="Last updated" className="text-xs text-muted-foreground">
                    {date(secret.updated_at)}
                  </TableCell>
                  <TableCell>
                    <div className="flex flex-wrap gap-2">
                      <Button variant="warning" size="sm" onClick={() => openSecret(secret.name)}>
                        <ArrowClockwiseIcon aria-hidden="true" />
                        Replace
                      </Button>
                      <ConfirmAction
                        title={`Delete secret “${secret.name}”?`}
                        description="The encrypted value will be permanently deleted. Deletion is refused while a source, a resumable import, a service, a proxy or an alert channel still uses it."
                        label="Delete secret"
                        variant="destructive"
                        trigger={
                          <Button
                            variant="destructive"
                            size="sm"
                            aria-label={`Delete secret ${secret.name}`}
                          >
                            <TrashIcon aria-hidden="true" />
                            Delete
                          </Button>
                        }
                        action={async () => {
                          await api<void>(`/secrets/${encodeURIComponent(secret.name)}`, {
                            method: 'DELETE',
                            body: JSON.stringify({ revision: secret.revision }),
                          })
                          notify(`Secret “${secret.name}” was deleted.`)
                          await queryClient.invalidateQueries({ queryKey: QUERY_KEYS.secrets })
                        }}
                      />
                    </div>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      ) : (
        !secrets.isError && (
          <Empty
            icon={KeyIcon}
            title={filtered ? 'No secrets match these filters' : 'The vault contains no secrets'}
            description={
              filtered
                ? 'Clear the filters to see your other secrets.'
                : 'Add the keys, passwords or cookies your sources need. The server never returns their values.'
            }
          />
        )
      )}
      <Dialog
        open={Boolean(editing)}
        unsavedChanges={{
          dirty: value !== '' || (editing !== null && name !== editing.name),
          label: 'secret',
          pending: busy,
        }}
        onOpenChange={(open) => {
          if (!open && !busy) {
            setEditing(null)
            setValue('')
            save.reset()
          }
        }}
      >
        <DialogContent showCloseButton={!busy}>
          <DialogHeader>
            <DialogTitle>{editing?.rotate ? 'Replace secret value' : 'Create secret'}</DialogTitle>
            <DialogDescription>
              {editing?.rotate
                ? `Replace “${editing.name}” immediately in every configuration using this reference. The previous value cannot be retrieved.`
                : 'The value is encrypted after saving and cannot be retrieved from this console.'}
            </DialogDescription>
          </DialogHeader>
          <form
            className="space-y-4"
            autoComplete="off"
            onSubmit={(event) => {
              event.preventDefault()
              if (!busy) save.mutate()
            }}
          >
            <div className="field">
              <Label
                htmlFor="secret-name"
                help={
                  <>
                    Letters, digits, hyphens and underscores. Sources use this name as a reference.
                  </>
                }
              >
                Reference name
              </Label>
              <Input
                id="secret-name"
                required
                pattern="[A-Za-z0-9][A-Za-z0-9_-]*"
                maxLength={128}
                placeholder="tracker_api_key"
                value={name}
                readOnly={editing?.rotate}
                disabled={busy}
                onChange={(event) => {
                  setName(event.target.value)
                  save.reset()
                  review.reset()
                }}
                spellCheck={false}
                autoComplete="off"
              />
            </div>
            <div className="field">
              <Label htmlFor="secret-value">{editing?.rotate ? 'New value' : 'Secret value'}</Label>
              <Input
                id="secret-value"
                type="password"
                placeholder={editing?.rotate ? 'Enter new secret value' : 'Enter secret value'}
                revealLabel={editing?.rotate ? 'new secret value' : 'secret value'}
                required
                value={value}
                disabled={busy}
                onChange={(event) => {
                  setValue(event.target.value)
                  save.reset()
                  review.reset()
                }}
                autoComplete="new-password"
                spellCheck={false}
              />
            </div>
            <ErrorNotice error={save.error} />
            <ErrorNotice error={review.error} />
            {save.error instanceof ApiError && save.error.status === 409 && (
              <div className="notice notice-warning space-y-3" role="status">
                <p className="text-xs leading-5">
                  {editing?.rotate
                    ? 'This secret changed elsewhere. Load its latest revision, then review before replacing it. Your new value will be kept.'
                    : 'This name already holds a different value. Your input has been kept. Choose an unused name, or cancel and use Replace on the existing entry.'}
                </p>
                {editing?.rotate && (
                  <Button
                    type="button"
                    variant="outline"
                    disabled={busy}
                    loading={review.isPending}
                    onClick={() => review.mutate(editing.name)}
                  >
                    <ArrowClockwiseIcon aria-hidden="true" />
                    Load latest revision
                  </Button>
                )}
              </div>
            )}
            <FormStatus
              dirty={value !== '' || (editing !== null && name !== editing.name)}
              saving={save.isPending}
            />
            <DialogFooter>
              <Button
                type="submit"
                variant={editing?.rotate ? 'warning' : 'default'}
                disabled={busy || !value || !name}
                loading={save.isPending}
              >
                {editing?.rotate ? (
                  <ArrowClockwiseIcon aria-hidden="true" />
                ) : (
                  <PlusIcon aria-hidden="true" />
                )}
                {editing?.rotate ? 'Confirm replacement' : 'Create secret'}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  )
}
