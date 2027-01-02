import { FloppyDiskIcon } from '@phosphor-icons/react'
import { useState } from 'react'
import { useMutation } from '@tanstack/react-query'
import { api, isConflictError, ApiError } from '@/lib/api'
import { everyOption } from '@/lib/every-option'
import { useNotification } from '@/lib/notifications'
import {
  notificationChannelTypeGroups,
  notificationChannelTypes,
  ntfyPriorities,
  type NotificationChannel,
  type NotificationChannelType,
} from '@/lib/alerts'
import { ErrorNotice } from '@/components/common'
import { SecretPicker } from '@/features/administration/components/secret-picker'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Disclosure } from '@/components/ui/disclosure'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import type { Items } from '@/lib/types'
import { rebaseDraft } from '@/lib/rebase-draft'
import { RevisionConflict } from '@/components/revision-form-footer'

export function channelBody(channel: NotificationChannel, enabled = channel.enabled) {
  return JSON.stringify({
    name: channel.name,
    type: channel.type,
    enabled,
    is_default: channel.is_default,
    allow_trusted: channel.allow_trusted,
    config: everyOption(channel.config, {
      username: true,
      server_url: true,
      topic: true,
      priority: true,
      chat_id: true,
      thread_id: true,
      header_name: true,
    }),
    secret_ref: channel.secret_ref ?? '',
    header_secret_ref: channel.header_secret_ref ?? '',
    revision: channel.revision,
  })
}

export function ChannelEditorDialog({
  original,
  close,
  saved,
}: {
  original: NotificationChannel
  close: () => void
  saved: () => Promise<unknown>
}) {
  const [base, setBase] = useState<NotificationChannel>(original)
  const [value, setValue] = useState<NotificationChannel>(original)
  const notify = useNotification()
  const changed = JSON.stringify(value) !== JSON.stringify(base)
  const dirty = !original.id || changed

  const mutation = useMutation({
    mutationFn: () =>
      api<NotificationChannel>(
        `/notifications/channels${original.id ? '/' + encodeURIComponent(original.id) : ''}`,
        {
          method: original.id ? 'PUT' : 'POST',
          body: channelBody(value),
        },
      ),
    onSuccess: async () => {
      await saved()
      notify(original.id ? 'Notification channel updated.' : 'Notification channel created.')
      close()
    },
  })
  const conflict = isConflictError(mutation.error)
  const reload = useMutation({
    mutationFn: async () => {
      const { items } = await api<Items<NotificationChannel>>('/notifications/channels')
      const latest = items?.find((channel) => channel.id === original.id)
      if (!latest) throw new ApiError(404, 'This channel no longer exists.')
      return latest
    },
    onSuccess: (latest) => {
      setValue((draft) => rebaseDraft(draft, base, latest))
      setBase(latest)
      mutation.reset()
    },
  })
  const busy = mutation.isPending || reload.isPending

  const selectedType = notificationChannelTypes.find((t) => t.value === value.type)

  function setType(nextType: NotificationChannelType) {
    setValue({
      ...value,
      type: nextType,
      config:
        nextType === 'ntfy'
          ? { server_url: 'https://ntfy.sh', topic: '', priority: '' }
          : nextType === 'gotify'
            ? { server_url: '', priority: '5' }
            : {},
      secret_ref: '',
      header_secret_ref: '',
    })
    mutation.reset()
  }

  return (
    <Dialog
      open
      unsavedChanges={{
        dirty: changed,
        label: 'Notification channel',
        pending: mutation.isPending,
      }}
      onOpenChange={(open) => {
        if (!open && !mutation.isPending) close()
      }}
    >
      <DialogContent showCloseButton={!mutation.isPending}>
        <DialogHeader>
          <div className="flex flex-wrap items-center justify-between gap-4">
            <DialogTitle>
              {original.id ? 'Edit notification channel' : 'Add notification channel'}
            </DialogTitle>
            <Switch
              aria-label="Enable channel"
              checked={value.enabled}
              disabled={mutation.isPending}
              onCheckedChange={(enabled) => setValue({ ...value, enabled })}
            />
          </div>
          <DialogDescription>
            Credentials and webhook URLs are stored encrypted in Secrets and never exposed to
            trusted users.
          </DialogDescription>
        </DialogHeader>

        <form
          className="space-y-4"
          onSubmit={(event) => {
            event.preventDefault()
            if (!busy) mutation.mutate()
          }}
        >
          <fieldset className="min-w-0 space-y-4" disabled={busy}>
            <div className="field">
              <Label htmlFor="channel-name">Name</Label>
              <Input
                id="channel-name"
                required
                maxLength={160}
                placeholder="e.g. Movie alerts"
                value={value.name}
                onChange={(event) => setValue({ ...value, name: event.target.value })}
              />
            </div>

            <div className="field">
              <Label htmlFor="channel-type" help={selectedType?.description}>
                Type
              </Label>
              <select
                id="channel-type"
                className="native-select"
                value={value.type}
                onChange={(event) => setType(event.target.value as NotificationChannelType)}
              >
                {notificationChannelTypeGroups.map((group) => (
                  <optgroup key={group.label} label={group.label}>
                    {group.options.map((option) => (
                      <option key={option.value} value={option.value}>
                        {option.label}
                      </option>
                    ))}
                  </optgroup>
                ))}
              </select>
            </div>

            {value.type === 'discord' && (
              <>
                <SecretPicker
                  label="Discord webhook URL"
                  help="Copy the webhook URL from your Discord channel settings (Integrations → Webhooks)."
                  value={value.secret_ref ?? ''}
                  savedValue={original.secret_ref}
                  prefix="discord-webhook"
                  addLabel="Add webhook URL"
                  valueLabel="Discord webhook URL"
                  valuePlaceholder="https://discord.com/api/webhooks/…"
                  required
                  onChange={(secret_ref) => setValue({ ...value, secret_ref })}
                />
                <Disclosure
                  data-settings-section="Options"
                  title={
                    <span className="flex flex-wrap items-center justify-between gap-2">
                      <span>Options</span>
                      {Boolean(value.config.username || value.config.thread_id) && (
                        <span className="text-xs font-normal text-muted-foreground">
                          Configured
                        </span>
                      )}
                    </span>
                  }
                >
                  <div className="form-grid">
                    <div className="field">
                      <Label htmlFor="channel-discord-username">Display name</Label>
                      <Input
                        id="channel-discord-username"
                        maxLength={80}
                        placeholder="AIOSources"
                        value={value.config.username ?? ''}
                        onChange={(event) =>
                          setValue({
                            ...value,
                            config: { ...value.config, username: event.target.value },
                          })
                        }
                      />
                    </div>
                    <div className="field">
                      <Label htmlFor="channel-discord-thread">Thread ID</Label>
                      <Input
                        id="channel-discord-thread"
                        inputMode="numeric"
                        placeholder="e.g. 1234567890123456789"
                        value={value.config.thread_id ?? ''}
                        onChange={(event) =>
                          setValue({
                            ...value,
                            config: { ...value.config, thread_id: event.target.value },
                          })
                        }
                      />
                    </div>
                  </div>
                </Disclosure>
              </>
            )}

            {value.type === 'ntfy' && (
              <>
                <div className="field">
                  <Label htmlFor="channel-ntfy-url">Server URL</Label>
                  <Input
                    id="channel-ntfy-url"
                    type="url"
                    placeholder="https://ntfy.sh"
                    value={value.config.server_url ?? ''}
                    onChange={(event) =>
                      setValue({
                        ...value,
                        config: { ...value.config, server_url: event.target.value },
                      })
                    }
                  />
                </div>
                <div className="form-grid">
                  <div className="field">
                    <Label htmlFor="channel-ntfy-topic">Topic</Label>
                    <Input
                      id="channel-ntfy-topic"
                      required
                      maxLength={64}
                      placeholder="e.g. aiosources-releases"
                      value={value.config.topic ?? ''}
                      onChange={(event) =>
                        setValue({
                          ...value,
                          config: { ...value.config, topic: event.target.value },
                        })
                      }
                    />
                  </div>
                  <div className="field">
                    <Label htmlFor="channel-ntfy-priority">Priority</Label>
                    <select
                      id="channel-ntfy-priority"
                      className="native-select w-full"
                      value={value.config.priority ?? ''}
                      onChange={(event) =>
                        setValue({
                          ...value,
                          config: { ...value.config, priority: event.target.value },
                        })
                      }
                    >
                      {ntfyPriorities.map((option) => (
                        <option key={option.value} value={option.value}>
                          {option.label}
                        </option>
                      ))}
                    </select>
                  </div>
                </div>
                <Disclosure
                  data-settings-section="Authentication"
                  title={
                    <span className="flex flex-wrap items-center justify-between gap-2">
                      <span>Authentication</span>
                      {Boolean(value.secret_ref) && (
                        <span className="text-xs font-normal text-muted-foreground">
                          Configured
                        </span>
                      )}
                    </span>
                  }
                >
                  <SecretPicker
                    label="Access token or credentials"
                    help="Leave empty for a public topic, or store an ntfy access token (tk_…) or username:password."
                    value={value.secret_ref ?? ''}
                    savedValue={original.secret_ref}
                    prefix="ntfy-auth"
                    addLabel="Add token"
                    valueLabel="Token or username:password"
                    valuePlaceholder="tk_… or username:password"
                    onChange={(secret_ref) => setValue({ ...value, secret_ref })}
                  />
                </Disclosure>
              </>
            )}

            {value.type === 'gotify' && (
              <>
                <div className="field">
                  <Label htmlFor="channel-gotify-url">Server URL</Label>
                  <Input
                    id="channel-gotify-url"
                    type="url"
                    required
                    placeholder="https://gotify.example"
                    value={value.config.server_url ?? ''}
                    onChange={(event) =>
                      setValue({
                        ...value,
                        config: { ...value.config, server_url: event.target.value },
                      })
                    }
                  />
                </div>
                <div className="field">
                  <Label htmlFor="channel-gotify-priority">Priority (0–10)</Label>
                  <Input
                    id="channel-gotify-priority"
                    type="number"
                    min={0}
                    max={10}
                    step={1}
                    placeholder="5"
                    value={value.config.priority ?? ''}
                    onChange={(event) =>
                      setValue({
                        ...value,
                        config: { ...value.config, priority: event.target.value },
                      })
                    }
                  />
                </div>
                <SecretPicker
                  label="Application token"
                  help="Create an application in Gotify and store its app token in Secrets."
                  value={value.secret_ref ?? ''}
                  savedValue={original.secret_ref}
                  prefix="gotify-token"
                  addLabel="Add app token"
                  valueLabel="Gotify application token"
                  required
                  onChange={(secret_ref) => setValue({ ...value, secret_ref })}
                />
              </>
            )}

            {value.type === 'telegram' && (
              <>
                <SecretPicker
                  label="Bot API token"
                  help="Create a token with @BotFather. No bot server needs to run: AIOSources sends a stateless HTTP POST request."
                  value={value.secret_ref ?? ''}
                  savedValue={original.secret_ref}
                  prefix="telegram-token"
                  addLabel="Add bot token"
                  valueLabel="Telegram Bot API token"
                  valuePlaceholder="123456789:ABC…"
                  required
                  onChange={(secret_ref) => setValue({ ...value, secret_ref })}
                />
                <div className="field">
                  <Label
                    htmlFor="channel-telegram-chat"
                    help="Numeric chat/group ID (e.g. -1001234567890) or public @channel username."
                  >
                    Chat ID
                  </Label>
                  <Input
                    id="channel-telegram-chat"
                    required
                    placeholder="-1001234567890 or @channel"
                    value={value.config.chat_id ?? ''}
                    onChange={(event) =>
                      setValue({
                        ...value,
                        config: { ...value.config, chat_id: event.target.value },
                      })
                    }
                  />
                </div>
                <Disclosure
                  data-settings-section="Options"
                  title={
                    <span className="flex flex-wrap items-center justify-between gap-2">
                      <span>Options</span>
                      {Boolean(value.config.thread_id) && (
                        <span className="text-xs font-normal text-muted-foreground">
                          Configured
                        </span>
                      )}
                    </span>
                  }
                >
                  <div className="field">
                    <Label htmlFor="channel-telegram-thread">Topic ID</Label>
                    <Input
                      id="channel-telegram-thread"
                      inputMode="numeric"
                      placeholder="e.g. 42"
                      value={value.config.thread_id ?? ''}
                      onChange={(event) =>
                        setValue({
                          ...value,
                          config: { ...value.config, thread_id: event.target.value },
                        })
                      }
                    />
                  </div>
                </Disclosure>
              </>
            )}

            {value.type === 'slack' && (
              <SecretPicker
                label="Incoming webhook URL"
                help="Works with both Slack and Mattermost incoming webhook URLs."
                value={value.secret_ref ?? ''}
                savedValue={original.secret_ref}
                prefix="slack-webhook"
                addLabel="Add webhook URL"
                valueLabel="Incoming webhook URL"
                valuePlaceholder="https://hooks.slack.com/services/…"
                required
                onChange={(secret_ref) => setValue({ ...value, secret_ref })}
              />
            )}

            {value.type === 'webhook' && (
              <>
                <SecretPicker
                  label="Webhook URL"
                  help="Receives a structured JSON POST payload containing the title, release details and direct link."
                  value={value.secret_ref ?? ''}
                  savedValue={original.secret_ref}
                  prefix="webhook-url"
                  addLabel="Add webhook URL"
                  valueLabel="Webhook URL"
                  valuePlaceholder="https://hooks.example/alerts"
                  required
                  onChange={(secret_ref) => setValue({ ...value, secret_ref })}
                />
                <Disclosure
                  data-settings-section="Authentication header"
                  title={
                    <span className="flex flex-wrap items-center justify-between gap-2">
                      <span>Authentication header</span>
                      {Boolean(value.config.header_name || value.header_secret_ref) && (
                        <span className="text-xs font-normal text-muted-foreground">
                          Configured
                        </span>
                      )}
                    </span>
                  }
                >
                  <div className="field">
                    <Label htmlFor="channel-webhook-header">Header name</Label>
                    <Input
                      id="channel-webhook-header"
                      maxLength={64}
                      placeholder="e.g. Authorization or X-Webhook-Secret"
                      value={value.config.header_name ?? ''}
                      onChange={(event) =>
                        setValue({
                          ...value,
                          config: { ...value.config, header_name: event.target.value },
                        })
                      }
                    />
                  </div>
                  <SecretPicker
                    label="Header value"
                    value={value.header_secret_ref ?? ''}
                    savedValue={original.header_secret_ref}
                    prefix="webhook-header"
                    addLabel="Add header value"
                    valueLabel="Header value"
                    valuePlaceholder="Bearer …"
                    onChange={(header_secret_ref) => setValue({ ...value, header_secret_ref })}
                  />
                </Disclosure>
              </>
            )}

            <div className="space-y-3 pt-1">
              <div className="switch-row">
                <Label htmlFor="channel-default">Default channel</Label>
                <Switch
                  id="channel-default"
                  checked={value.is_default}
                  onCheckedChange={(is_default) => setValue({ ...value, is_default })}
                />
              </div>
              <div className="switch-row">
                <Label
                  htmlFor="channel-allow-trusted"
                  help="Allow trusted users with the release alerts permission to send alerts to this channel without seeing its URL or credentials."
                >
                  Allow trusted users
                </Label>
                <Switch
                  id="channel-allow-trusted"
                  checked={value.allow_trusted}
                  onCheckedChange={(allow_trusted) => setValue({ ...value, allow_trusted })}
                />
              </div>
            </div>
          </fieldset>

          <ErrorNotice error={reload.error} />
          {conflict ? (
            <RevisionConflict
              subject="This channel"
              reload="keep"
              reloading={reload.isPending}
              onReload={() => reload.mutate()}
            />
          ) : (
            <ErrorNotice error={mutation.error} />
          )}

          <DialogFooter>
            <Button
              type="submit"
              disabled={!dirty || conflict || reload.isPending}
              loading={mutation.isPending}
            >
              <FloppyDiskIcon aria-hidden="true" />
              {original.id ? 'Save' : 'Create channel'}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
