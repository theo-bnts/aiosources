export { SourceStatisticsPage } from '@/features/sources/pages/indexer-statistics'
import { VideoStatisticsPage } from './video-statistics'
import { BookStatisticsPage } from './book-statistics'
import { DebridStatisticsPage } from '@/features/debrid/pages/statistics'
import { GameStatisticsPage } from './game-statistics'
import { SoftwareStatisticsPage } from './software-statistics'
import { MusicStatisticsPage } from './music-statistics'

export function AIOStatisticsPage({
  section,
}: {
  section: 'videos' | 'games' | 'software' | 'music' | 'books' | 'debrid'
}) {
  if (section === 'games') return <GameStatisticsPage />
  if (section === 'software') return <SoftwareStatisticsPage />
  if (section === 'music') return <MusicStatisticsPage />
  if (section === 'books') return <BookStatisticsPage />
  return section === 'debrid' ? <DebridStatisticsPage /> : <VideoStatisticsPage />
}
