import { ArrowRightIcon } from '@phosphor-icons/react'
import { Link } from 'react-router-dom'
import { useSourceNames } from '@/lib/source-names'
import type { Torrent } from '@/lib/types'
import { OccurrenceLink } from '@/app/navigation/occurrence-navigation'
import { exactField } from '@/features/sources/lib/lossless-json'
import { bytes, useDate } from '@/lib/format'
import { useListViewState } from '@/app/navigation/detail-navigation'
import { rawRecordPath } from '@/app/navigation/routes'
import { Button } from '@/components/ui/button'
import { InfoTip } from '@/components/ui/info-tip'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'

export function TorrentTable({
  items,
  onOpen,
}: {
  items: Torrent[]
  onOpen?: (torrent: Torrent, target: HTMLElement) => void
}) {
  const date = useDate()
  const sourceName = useSourceNames()
  const listState = useListViewState()
  return (
    <div className="table-frame">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>Title / source ID</TableHead>
            <TableHead>Source</TableHead>
            <TableHead>Size</TableHead>
            <TableHead>Last seen</TableHead>
            <TableHead>
              <span className="sr-only">Open processed record</span>
            </TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {items.map((torrent) => (
            <TableRow key={torrent.occurrence_id}>
              <TableCell className="min-w-64 max-w-lg whitespace-normal">
                <OccurrenceLink
                  className="data-link text-left font-medium leading-6"
                  occurrenceId={torrent.occurrence_id}
                  torrent={torrent}
                  onClick={(event) => {
                    if (
                      onOpen &&
                      !event.ctrlKey &&
                      !event.metaKey &&
                      !event.shiftKey &&
                      !event.altKey &&
                      event.button === 0
                    ) {
                      event.preventDefault()
                      onOpen(torrent, event.currentTarget)
                    }
                  }}
                >
                  {torrent.fields?.title != null ? exactField(torrent.fields.title) : 'Untitled'}
                </OccurrenceLink>
                <p className="mono mt-1 break-all text-muted-foreground">{torrent.source_id}</p>
              </TableCell>
              <TableCell className="text-xs">
                {sourceName(torrent.provider_id)}
                {torrent.origin && <p className="mt-1 text-muted-foreground">Remote · read-only</p>}
              </TableCell>
              <TableCell
                className="font-mono text-xs"
                title={
                  torrent.fields?.size != null
                    ? `${exactField(torrent.fields.size)} bytes`
                    : undefined
                }
              >
                {bytes(torrent.fields?.size)}
              </TableCell>
              <TableCell className="text-xs text-muted-foreground">
                {date(torrent.last_seen_at)}
              </TableCell>
              <TableCell>
                {torrent.raw_id != null ? (
                  <Button asChild variant="ghost" size="icon">
                    <Link
                      to={rawRecordPath(torrent.raw_id)}
                      state={listState}
                      aria-label={`Open processed record for ${torrent.source_id}`}
                    >
                      <ArrowRightIcon aria-hidden="true" />
                    </Link>
                  </Button>
                ) : (
                  <InfoTip label="Processed record unavailable">
                    The processed record is not available for this occurrence. Open its title to
                    view the retained torrent information.
                  </InfoTip>
                )}
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </div>
  )
}
