import { CheckIcon, PlusIcon } from '@phosphor-icons/react'
import {
  buildStremioInstallURL,
  parseHttpEndpoint,
} from '@/features/connections/lib/connection-options'
import type { SharePassword } from '@/features/connections/lib/catalog-types'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { CopyButton } from '@/components/copy-button'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogFooter,
} from '@/components/ui/dialog'
import { TorznabAddressFields } from '@/features/connections/components/torznab-address-fields'
import { shareExpired } from '@/features/connections/lib/share-state'

export function PasswordDialog({
  credential,
  onClose,
}: {
  credential: SharePassword
  onClose: () => void
}) {
  const stremio = credential.share.format === 'stremio'
  const torznab = credential.share.format === 'torznab'
  const kind = stremio ? 'manifest URL' : torznab ? 'API key' : 'password'
  const manifest =
    stremio && credential.share.url
      ? (parseHttpEndpoint(
          `${credential.share.url}.${credential.password}/manifest.json`,
        )?.toString() ?? '')
      : ''
  const installURL = buildStremioInstallURL(manifest)
  const secret = stremio ? manifest : credential.password
  return (
    <Dialog
      open
      unsavedChanges={{ dirty: true, label: `${credential.share.format || 'catalog'} ${kind}` }}
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
    >
      <DialogContent className="sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>Save this {kind} now</DialogTitle>
          <DialogDescription>
            This is the only time the {kind} for “{credential.share.name}” is shown. Closing this
            dialog clears it from the page. The server cannot retrieve it later.
          </DialogDescription>
        </DialogHeader>
        <div className="field">
          <Label htmlFor="created-share-password">
            {stremio ? 'Manifest URL' : torznab ? 'Torznab API key' : 'Sharing password'}
          </Label>
          <Input
            id="created-share-password"
            type="password"
            revealLabel={kind}
            readOnly
            autoComplete="off"
            spellCheck={false}
            value={secret}
            className="font-mono text-xs"
          />
        </div>
        <div className="toolbar items-start">
          <CopyButton
            value={secret}
            label={`Copy ${kind}`}
            manualCopyMessage={`Clipboard access is unavailable. Reveal the ${kind} and copy it manually.`}
            successMessage="Copied to your clipboard. Keep it private."
          />
          {stremio && installURL && (
            <Button asChild variant="outline">
              <a href={installURL}>
                <PlusIcon aria-hidden="true" />
                Install in Stremio
              </a>
            </Button>
          )}
        </div>
        <p
          className={
            shareExpired(credential.share) || !credential.share.enabled
              ? 'notice notice-warning'
              : 'notice'
          }
        >
          {shareExpired(credential.share)
            ? 'This access has expired; update its expiration before using it.'
            : credential.share.enabled
              ? 'This access is enabled.'
              : 'This access is disabled; enable it separately.'}{' '}
          {stremio
            ? 'Install this manifest in Stremio, Nuvio, or AIOStreams. Keep the link private.'
            : torznab
              ? 'Enter the URL, API path and API key in your Torznab client. Keep the key private.'
              : 'Send the catalog URL and password securely. Never append the password to the URL.'}
        </p>
        {torznab && credential.share.url && (
          <TorznabAddressFields id="created-share" url={credential.share.url} />
        )}
        {!stremio && !torznab && credential.share.url && (
          <div className="field">
            <Label htmlFor="created-share-url">Catalog URL</Label>
            <Input
              id="created-share-url"
              readOnly
              value={credential.share.url}
              className="font-mono text-xs"
            />
            <CopyButton value={credential.share.url} label="Copy catalog URL" />
          </div>
        )}
        <DialogFooter>
          <Button onClick={onClose}>
            <CheckIcon aria-hidden="true" />I have saved the {kind}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
