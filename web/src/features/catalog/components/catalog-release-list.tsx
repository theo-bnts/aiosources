import { Link } from 'react-router-dom'
import { usePublicSearch } from '@/features/catalog/lib/public-search'
import { routes, visitorRoutes } from '@/app/navigation/routes'
import { serviceNames } from '@/lib/debrid-providers'
import { number } from '@/lib/format'
import { providerErrors } from '@/lib/provider-call'
import { hasVisitorPersonalDebrid } from '@/features/connections/components/public-connection-fields'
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
  return (
    <>
      {failures.length > 0 && (
        <p role="status" className="notice notice-warning notice-compact">
          Some releases could not be checked. {failures.join(' · ')}
        </p>
      )}
      <div className="table-frame">
        <Table className="max-md:block max-md:[&_thead]:sr-only max-md:[&_tbody]:block max-md:[&_tr]:grid max-md:[&_tr]:grid-cols-1 max-md:[&_td]:block">
          <TableHeader>
            <TableRow>
              <TableHead>{discloseSources ? 'Version / source' : 'Version'}</TableHead>
              <TableHead>Download</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {items.map((release) => (
              <TableRow key={release.occurrence_id}>
                <TableCell className="max-w-xl align-top whitespace-normal">
                  <ReleasePresentation release={release} />
                  <ReleaseSeeders seeders={release.seeders} />
                </TableCell>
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
                    <p className="help">
                      {visitor ? (
                        hasVisitorPersonalDebrid(visitor.info) ? (
                          <>
                            <Link
                              className="data-link"
                              to={visitorRoutes(visitor.trusted ? '/trusted' : '/public').debrid}
                            >
                              Configure a debrid service
                            </Link>{' '}
                            to download this version.
                          </>
                        ) : (
                          'No service is available for this version.'
                        )
                      ) : (
                        <>
                          <Link className="data-link" to={routes.debrid.settings}>
                            Configure a debrid service
                          </Link>{' '}
                          to download this version.
                        </>
                      )}
                    </p>
                  )}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </div>
    </>
  )
}
