import { CatalogCover } from '@/features/catalog/components/catalog-cover'
import { catalogSubtypeLabel } from '@/lib/catalog-cards'

import type { CatalogTitle } from '@/features/catalog/lib/catalog-search-types'

const softwarePlatformLabels: Record<string, string> = {
  windows: 'Windows',
  macos: 'macOS',
  linux: 'Linux',
  android: 'Android',
  ios: 'iOS',
}

function TitleDetails({ title }: { title: CatalogTitle }) {
  const parts = [
    catalogSubtypeLabel(title),
    title.vendor,
    title.software_platforms?.length
      ? title.software_platforms.map((p) => softwarePlatformLabels[p] ?? p).join(', ')
      : null,
    title.latest_version ? `v${title.latest_version.replace(/^v/i, '')}` : null,
    title.license ? title.license : null,
    title.platforms?.length ? title.platforms.map((p) => p.name).join(', ') : null,
    title.authors?.length ? title.authors.join(', ') : null,
    title.artists?.length ? title.artists.join(', ') : null,
    title.years.length > 0 ? title.years.join(', ') : null,
    title.labels?.length ? title.labels.slice(0, 3).join(', ') : null,
    title.imdb,
  ].filter(Boolean)
  return <p className="help break-words">{parts.join(' · ')}</p>
}

export function CatalogTitleSummary({ title }: { title: CatalogTitle }) {
  return (
    <div className="flex min-w-0 items-start gap-4">
      <CatalogCover
        src={title.cover}
        book={title.type === 'book'}
        game={title.type === 'game'}
        software={title.type === 'software'}
        music={title.type === 'music'}
        large
      />
      <div className="min-w-0 space-y-2">
        <TitleDetails title={title} />
        {title.type === 'software' && title.description && (
          <p className="text-sm text-muted-foreground">{title.description}</p>
        )}
        {title.type === 'software' && (title.winget_id || title.homebrew_cask || title.nvd_cpe) && (
          <div className="flex flex-wrap gap-x-4 gap-y-1">
            {title.winget_id &&
              /^[A-Za-z0-9][A-Za-z0-9._+-]{0,127}\.[A-Za-z0-9][A-Za-z0-9._+-]{0,127}$/.test(
                title.winget_id,
              ) &&
              !title.winget_id.includes('..') && (
                <a
                  className="data-link text-sm"
                  href={`https://github.com/microsoft/winget-pkgs/tree/master/manifests/${title.winget_id[0].toLowerCase()}/${title.winget_id.split('.').map(encodeURIComponent).join('/')}`}
                  target="_blank"
                  rel="noopener noreferrer"
                >
                  View on WinGet
                </a>
              )}
            {title.homebrew_cask &&
              /^[a-z0-9][a-z0-9@+._-]{0,127}$/.test(title.homebrew_cask) &&
              !title.homebrew_cask.includes('..') && (
                <a
                  className="data-link text-sm"
                  href={`https://formulae.brew.sh/cask/${encodeURIComponent(title.homebrew_cask)}`}
                  target="_blank"
                  rel="noopener noreferrer"
                >
                  View on Homebrew
                </a>
              )}
            {title.nvd_cpe &&
              /^cpe:2\.3:[ao]:[a-z0-9][a-z0-9._+-]{0,127}:[a-z0-9][a-z0-9._+-]{0,127}$/.test(
                title.nvd_cpe,
              ) && (
                <a
                  className="data-link text-sm"
                  href={`https://nvd.nist.gov/products/cpe/search/results?namingFormat=2.3&keyword=${encodeURIComponent(title.nvd_cpe)}`}
                  target="_blank"
                  rel="noopener noreferrer"
                >
                  View on NVD CPE
                </a>
              )}
          </div>
        )}
        {title.openlibrary && /^OL[1-9][0-9]*[MW]$/.test(title.openlibrary) && (
          <a
            className="data-link text-sm"
            href={`https://openlibrary.org/${title.openlibrary.endsWith('M') ? 'books' : 'works'}/${title.openlibrary}`}
            target="_blank"
            rel="noopener noreferrer"
          >
            View on Open Library
          </a>
        )}
        {title.musicbrainz &&
          /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/.test(
            title.musicbrainz,
          ) && (
            <div className="flex flex-wrap gap-x-4 gap-y-1">
              <a
                className="data-link text-sm"
                href={`https://musicbrainz.org/release-group/${title.musicbrainz}`}
                target="_blank"
                rel="noopener noreferrer"
              >
                View on MusicBrainz
              </a>
              {title.discogs_ids?.[0] &&
                /^(?:master|release):[1-9][0-9]*$/.test(title.discogs_ids[0]) && (
                  <a
                    className="data-link text-sm"
                    href={`https://www.discogs.com/${title.discogs_ids[0].replace(':', '/')}`}
                    target="_blank"
                    rel="noopener noreferrer"
                  >
                    View on Discogs
                  </a>
                )}
              {title.wikidata_id && /^Q[1-9][0-9]*$/.test(title.wikidata_id) && (
                <a
                  className="data-link text-sm"
                  href={`https://www.wikidata.org/wiki/${title.wikidata_id}`}
                  target="_blank"
                  rel="noopener noreferrer"
                >
                  View on Wikidata
                </a>
              )}
            </div>
          )}
      </div>
    </div>
  )
}
