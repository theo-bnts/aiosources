import { Link } from 'react-router-dom'
import { usePublicSearch } from '@/features/catalog/lib/public-search'
import { routes, visitorRoutes } from '@/app/navigation/routes'
import { serviceNames } from '@/lib/debrid-providers'
import { number } from '@/lib/format'
import { providerErrors } from '@/lib/provider-call'
import {
  hasVisitorPersonalAnnounces,
  hasVisitorPersonalDebrid,
} from '@/features/connections/components/public-connection-fields'
import { ReleasePresentation } from '@/features/catalog/components/release-presentation'
import { DownloadAction } from '@/features/catalog/components/catalog-download'
import { Badge } from '@/components/ui/badge'
import { Spinner } from '@/components/ui/spinner'
import type {
  CatalogRelease,
  CatalogSeeders,
  CatalogSelection,
} from '@/features/catalog/lib/catalog-search-types'
import {
  Table,
  TableHeader,
  TableRow,
  TableHead,
  TableBody,
  TableCell,
} from '@/components/ui/table'

function ReleaseSeeders({ seeders }: { seeders?: CatalogSeeders }) {
  if (!seeders) return null
  if (seeders.state === 'checking') {
    return (
      <div data-slot="release-seeders" className="mt-2 flex flex-wrap items-center gap-2">
        <Badge variant="info" aria-busy="true">
          <Spinner label="Checking seeders" />
        </Badge>
      </div>
    )
  }
  if (seeders.state === 'known' && seeders.seeders !== undefined) {
    const count = seeders.seeders
    const label = `${number(count)} ${count === 1 ? 'seeder' : 'seeders'}`
    const title =
      seeders.leechers !== undefined
        ? `${label} · ${number(seeders.leechers)} ${seeders.leechers === 1 ? 'leecher' : 'leechers'}`
        : undefined
    return (
      <div data-slot="release-seeders" className="mt-2 flex flex-wrap items-center gap-2">
        <Badge variant={count > 0 ? 'success' : 'secondary'} title={title}>
          {label}
        </Badge>
      </div>
    )
  }
  return (
    <div data-slot="release-seeders" className="mt-2 flex flex-wrap items-center gap-2">
      <Badge variant="outline" className="text-muted-foreground">
        Seeders unknown
      </Badge>
    </div>
  )
}

export function CatalogReleaseList({
  items,
  serviceErrors,
  id,
  selection = {},
  discloseSources,
}: {
  items: CatalogRelease[]
  serviceErrors: Record<string, string>
  id: string
  selection?: CatalogSelection
  discloseSources: boolean
}) {
  const visitor = usePublicSearch()
  const failures = Object.entries(serviceErrors).map(
    ([service, code]) =>
      `${serviceNames[service] ?? service}: ${providerErrors[code] ?? 'Provider error'}`,
  )
  // Without any service the whole column would repeat the same sentence.
  const downloadable = items.some((release) => release.services.length > 0)
  const debridSettings = visitor
    ? visitorRoutes(visitor.trusted ? '/trusted' : '/public').debrid
    : routes.debrid.settings
  const announceNeeded =
    (!visitor || hasVisitorPersonalAnnounces(visitor.info)) &&
    items.some((release) =>
      release.services.some(
        (service) => !service.can_add && ['unknown', 'uncached'].includes(service.state),
      ),
    )
  return (
    <>
      {!downloadable && (
        <p className="notice notice-compact">
          {visitor && !hasVisitorPersonalDebrid(visitor.info) ? (
            'No service is available to download these versions.'
          ) : (
            <>
              <Link className="data-link" to={debridSettings}>
                Configure a debrid service
              </Link>{' '}
              to download these versions.
            </>
          )}
        </p>
      )}
      {announceNeeded && (
        <p className="notice notice-compact">
          Private sources without an announce URL allow cached downloads only. Add your announce URL
          in{' '}
          <Link className="data-link" to={debridSettings}>
            Debrid settings
          </Link>{' '}
          to enable uncached downloads.
        </p>
      )}
      {failures.length > 0 && (
        <p role="status" className="notice notice-warning notice-compact">
          Some releases could not be checked. {failures.join(' · ')}
        </p>
      )}
      <div className="table-frame">
        <Table stacked>
          <TableHeader>
            <TableRow>
              <TableHead>{discloseSources ? 'Version / source' : 'Version'}</TableHead>
              {downloadable && <TableHead>Download</TableHead>}
            </TableRow>
          </TableHeader>
          <TableBody>
            {items.map((release) => (
              <TableRow key={release.occurrence_id}>
                <TableCell className="max-w-xl align-top whitespace-normal">
                  <ReleasePresentation release={release} />
                  <ReleaseSeeders seeders={release.seeders} />
                </TableCell>
                {downloadable && (
                  <TableCell className="align-top whitespace-normal">
                    {release.services.length ? (
                      <div className="flex flex-wrap gap-5">
                        {release.services.map((service) => (
                          <DownloadAction
                            key={`${visitor?.scope ?? 'admin'}:${id}:${selection.season}:${selection.episode}:${release.occurrence_id}:${release.fingerprint}:${service.service}`}
                            workID={id}
                            release={release}
                            service={service}
                            selection={selection}
                          />
                        ))}
                      </div>
                    ) : (
                      <p className="help">No service is available for this version.</p>
                    )}
                  </TableCell>
                )}
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </div>
    </>
  )
}
