import {
  ChartBarIcon,
  ClockCounterClockwiseIcon,
  GearSixIcon,
  ListChecksIcon,
} from '@phosphor-icons/react'
import { Route } from 'react-router-dom'
import { IdentificationMatchesLayout } from '@/features/metadata/components/identification-matches'
import { WorkspaceLayout } from '@/app/navigation/workspace-layout'
import { routes } from '@/app/navigation/routes'
import {
  identificationCorrespondencesPath,
  identificationResultsPath,
  metadataSections,
} from '@/app/navigation/metadata-navigation'
import {
  AIOSourcesPage,
  AIOStatisticsPage,
  MatchingDiagnostics,
  OperationDetailPage,
  OperationHistoryPage,
  ReleaseCorrespondences,
} from '@/app/navigation/route-prefetch'
import { IdentificationStatisticsRoute } from '@/app/routes/legacy-redirects'

export const metadataRoutes = (
  <>
    {/* Metadata -> Catalogs */}
    {(['videos', 'games', 'software', 'music', 'books'] as const).map((section) => {
      const { label, statistics, settings, history } = metadataSections[section]
      return (
        <Route
          key={section}
          element={
            <WorkspaceLayout
              title={label}
              tabs={[
                { path: statistics, label: 'Statistics', icon: ChartBarIcon },
                { path: settings, label: 'Settings', icon: GearSixIcon },
                { path: history, label: 'History', icon: ClockCounterClockwiseIcon },
              ]}
            />
          }
        >
          <Route path={statistics} element={<AIOStatisticsPage section={section} />} />
          <Route path={settings} element={<AIOSourcesPage key={section} section={section} />} />
          <Route
            path={history}
            element={<OperationHistoryPage section="metadata" metadataSection={section} />}
          />
          <Route
            path={`${history}/:id`}
            element={<OperationDetailPage section="metadata" metadataSection={section} />}
          />
        </Route>
      )
    })}

    {/* Metadata -> Identification */}
    <Route
      element={
        <WorkspaceLayout
          title="Identification"
          tabs={[
            {
              path: routes.metadata.identification.statistics,
              label: 'Statistics',
              icon: ChartBarIcon,
            },
            {
              path: identificationResultsPath,
              matches: [identificationResultsPath, identificationCorrespondencesPath],
              label: 'Matches',
              icon: ListChecksIcon,
            },
            {
              path: routes.metadata.identification.settings,
              label: 'Settings',
              icon: GearSixIcon,
            },
            {
              path: routes.metadata.identification.history,
              label: 'History',
              icon: ClockCounterClockwiseIcon,
            },
          ]}
        />
      }
    >
      <Route
        path={routes.metadata.identification.statistics}
        element={<IdentificationStatisticsRoute />}
      />
      <Route
        path={identificationResultsPath}
        element={
          <IdentificationMatchesLayout view="results">
            <MatchingDiagnostics />
          </IdentificationMatchesLayout>
        }
      />
      <Route
        path={identificationCorrespondencesPath}
        element={
          <IdentificationMatchesLayout view="correspondences">
            <ReleaseCorrespondences />
          </IdentificationMatchesLayout>
        }
      />
      <Route
        path={routes.metadata.identification.settings}
        element={<AIOSourcesPage key="identification" section="identification" />}
      />
      <Route
        path={routes.metadata.identification.history}
        element={<OperationHistoryPage section="metadata" metadataSection="identification" />}
      />
      <Route
        path={`${routes.metadata.identification.history}/:id`}
        element={<OperationDetailPage section="metadata" metadataSection="identification" />}
      />
    </Route>
  </>
)
