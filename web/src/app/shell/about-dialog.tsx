import type { RefObject } from 'react'
import {
  ArrowUpRightIcon,
  BookOpenIcon,
  DatabaseIcon,
  DiscordLogoIcon,
  GithubLogoIcon,
  HeartIcon,
  InfoIcon,
} from '@phosphor-icons/react'
import { Button } from '@/components/ui/button'
import { buildVersion } from '@/lib/build-version'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from '@/components/ui/dialog'

export function AboutDialogTrigger({
  active = false,
  onClick,
  className,
  ref,
}: {
  active?: boolean
  onClick?: () => void
  className?: string
  ref?: RefObject<HTMLButtonElement | null>
}) {
  return (
    <Button
      ref={ref}
      variant="outline"
      size="icon"
      onClick={onClick}
      data-active={active ? 'true' : undefined}
      aria-expanded={active}
      className={`rounded-2xl ${active ? 'bg-primary/13 text-primary hover:bg-primary/20 hover:text-primary' : 'bg-black/25 hover:bg-white/10'} ${className ?? ''}`}
      aria-label="About AIOSources"
      title="About AIOSources"
    >
      <InfoIcon aria-hidden="true" />
    </Button>
  )
}

export function AboutDialog({
  open,
  onOpenChange,
  hideTrigger = false,
  returnFocusRef,
}: {
  open?: boolean
  onOpenChange?: (open: boolean) => void
  hideTrigger?: boolean
  returnFocusRef?: RefObject<HTMLButtonElement | null>
} = {}) {
  const embeddedVersion = document.querySelector<HTMLMetaElement>(
    'meta[name="application-version"]',
  )?.content
  const version = buildVersion(embeddedVersion)
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      {!hideTrigger && (
        <DialogTrigger asChild>
          <Button
            variant="outline"
            size="icon"
            className="rounded-2xl bg-black/25 hover:bg-white/10"
            aria-label="About AIOSources"
            title="About AIOSources"
          >
            <InfoIcon aria-hidden="true" />
          </Button>
        </DialogTrigger>
      )}
      <DialogContent
        aria-describedby={undefined}
        onCloseAutoFocus={
          hideTrigger && returnFocusRef
            ? (event) => {
                event.preventDefault()
                returnFocusRef.current?.focus({ preventScroll: true })
              }
            : undefined
        }
      >
        <DialogHeader>
          <DialogTitle className="flex min-w-0 items-center gap-2">
            <DatabaseIcon size={24} className="shrink-0 text-primary" aria-hidden="true" />
            <span className="min-w-0 break-words text-2xl">
              AIOSources{' '}
              <span className="text-sm font-normal text-muted-foreground">
                (
                {version.url ? (
                  <>
                    {version.release}.
                    <a
                      href={version.url}
                      target="_blank"
                      rel="noopener noreferrer"
                      className="data-link"
                      title="Open this commit on GitHub"
                    >
                      {version.build}
                    </a>
                  </>
                ) : (
                  version.display
                )}
                )
              </span>
            </span>
          </DialogTitle>
        </DialogHeader>
        <p className="text-sm leading-6 text-muted-foreground">
          Self-hosted, offline-first local indexer for movies, series, games, software, music and
          books, with debrid playback and app connectors.
        </p>
        <section aria-label="Project and support" className="grid gap-3 sm:grid-cols-2">
          <Button variant="outline" className="h-auto justify-start gap-3 px-4 py-3" asChild>
            <a
              href="https://github.com/theo-bnts/aiosources"
              target="_blank"
              rel="noopener noreferrer"
            >
              <GithubLogoIcon aria-hidden="true" />
              <span className="grid gap-1 text-left">
                <span>GitHub</span>
                <span className="help font-normal">Source code and releases</span>
              </span>
              <ArrowUpRightIcon className="ml-auto shrink-0" aria-hidden="true" />
            </a>
          </Button>
          <Button variant="outline" className="h-auto justify-start gap-3 px-4 py-3" asChild>
            <a
              href="https://github.com/theo-bnts/aiosources/blob/main/docs/QUICK_START.md"
              target="_blank"
              rel="noopener noreferrer"
            >
              <BookOpenIcon aria-hidden="true" />
              <span className="grid gap-1 text-left">
                <span>Documentation</span>
                <span className="help font-normal">Setup and feature guides</span>
              </span>
              <ArrowUpRightIcon className="ml-auto shrink-0" aria-hidden="true" />
            </a>
          </Button>
          <Button variant="outline" className="h-auto justify-start gap-3 px-4 py-3" asChild>
            <a href="https://discord.gg/BeWXEDsuQK" target="_blank" rel="noopener noreferrer">
              <DiscordLogoIcon aria-hidden="true" />
              <span className="grid gap-1 text-left">
                <span>Discord</span>
                <span className="help font-normal">Help in French only</span>
              </span>
              <ArrowUpRightIcon className="ml-auto shrink-0" aria-hidden="true" />
            </a>
          </Button>
          <Button variant="outline" className="h-auto justify-start gap-3 px-4 py-3" asChild>
            <a
              href="https://github.com/sponsors/theo-bnts"
              target="_blank"
              rel="noopener noreferrer"
            >
              <HeartIcon aria-hidden="true" />
              <span className="grid gap-1 text-left">
                <span>Support AIOSources</span>
                <span className="help font-normal">GitHub Sponsors</span>
              </span>
              <ArrowUpRightIcon className="ml-auto shrink-0" aria-hidden="true" />
            </a>
          </Button>
        </section>
        <p className="text-sm leading-6 text-muted-foreground">
          Use sources you are authorized to access and content you are entitled to use and share.
          Source definitions and service accounts are configured by you.
        </p>
        <section aria-label="Credits" className="space-y-3 border-t border-white/[0.06] pt-4">
          <div className="space-y-1.5">
            <p className="text-sm leading-6 text-muted-foreground">
              Film and series information and posters:{' '}
              <a
                href="https://www.themoviedb.org"
                target="_blank"
                rel="noopener noreferrer"
                className="data-link"
              >
                TMDB
              </a>
              .
            </p>
            <p className="text-xs leading-5 text-muted-foreground">
              <img
                src="/tmdb.svg"
                alt="TMDB"
                className="mr-2 inline-block h-2 w-auto align-baseline"
              />
              This product uses the TMDB API but is not endorsed or certified by TMDB.
            </p>
          </div>
          <p className="text-sm leading-6 text-muted-foreground">
            Game information and covers:{' '}
            <a
              href="https://www.igdb.com"
              target="_blank"
              rel="noopener noreferrer"
              className="data-link"
            >
              IGDB
            </a>
            .
          </p>
          <div className="space-y-1.5">
            <p className="text-sm leading-6 text-muted-foreground">
              Software information and icons:{' '}
              <a
                href="https://nvd.nist.gov"
                target="_blank"
                rel="noopener noreferrer"
                className="data-link"
              >
                NIST NVD
              </a>
              ,{' '}
              <a
                href="https://github.com/microsoft/winget-pkgs"
                target="_blank"
                rel="noopener noreferrer"
                className="data-link"
              >
                Microsoft WinGet
              </a>
              ,{' '}
              <a
                href="https://brew.sh"
                target="_blank"
                rel="noopener noreferrer"
                className="data-link"
              >
                Homebrew
              </a>{' '}
              and{' '}
              <a
                href="https://github.com/alielsokary/CaskFlow"
                target="_blank"
                rel="noopener noreferrer"
                className="data-link"
              >
                CaskFlow
              </a>{' '}
              (MIT).
            </p>
            <p className="text-xs leading-5 text-muted-foreground">
              This product uses the NVD API but is not endorsed or certified by the NVD.
            </p>
          </div>
          <p className="text-sm leading-6 text-muted-foreground">
            Music information and cover art:{' '}
            <a
              href="https://musicbrainz.org"
              target="_blank"
              rel="noopener noreferrer"
              className="data-link"
            >
              MusicBrainz
            </a>{' '}
            and{' '}
            <a
              href="https://coverartarchive.org"
              target="_blank"
              rel="noopener noreferrer"
              className="data-link"
            >
              Cover Art Archive
            </a>{' '}
            (MetaBrainz Foundation).
          </p>
          <p className="text-sm leading-6 text-muted-foreground">
            Book information and covers:{' '}
            <a
              href="https://openlibrary.org"
              target="_blank"
              rel="noopener noreferrer"
              className="data-link"
            >
              Open Library
            </a>
            .
          </p>
          <a
            href="/THIRD-PARTY-NOTICES.txt"
            target="_blank"
            rel="noopener noreferrer"
            className="data-link text-sm"
          >
            Software licenses and notices
          </a>
        </section>
      </DialogContent>
    </Dialog>
  )
}
