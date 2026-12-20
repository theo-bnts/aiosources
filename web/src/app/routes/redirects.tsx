import React from 'react'
import { Route } from 'react-router-dom'
import { metadataSections } from '@/app/navigation/metadata-navigation'
import { OperationDetailPage } from '@/app/navigation/route-prefetch'
import {
  LegacyActivity,
  LegacyIdentificationRoot,
  LegacyImportSettings,
  LegacyMetadata,
  LegacyParamRedirect,
  LegacyPublicLimits,
  LegacyRawHistory,
  LegacySecurityLimits,
  LegacySecuritySettings,
  PreserveRedirect,
  paramRedirects,
  staticRedirects,
} from '@/app/routes/legacy-redirects'

export const redirectRoutes = (
  <>
    {/* Canonical root redirects and legacy bookmark redirects (preserving search, hash, and state) */}
    {staticRedirects.map(([path, to]) => (
      <Route key={`redirect-${path}`} path={path} element={<PreserveRedirect to={to} />} />
    ))}
    {paramRedirects.map(([path, build]) => (
      <Route
        key={`param-redirect-${path}`}
        path={path}
        element={<LegacyParamRedirect build={build} />}
      />
    ))}
    {(['videos', 'games', 'software', 'music', 'books'] as const).map((section) => (
      <React.Fragment key={`metadata-redirects-${section}`}>
        <Route
          path={`metadata/catalogs/${section}`}
          element={<PreserveRedirect to={metadataSections[section].statistics} />}
        />
        <Route
          path={`metadata/${section}`}
          element={<PreserveRedirect to={metadataSections[section].statistics} />}
        />
        <Route
          path={`metadata/${section}/settings`}
          element={<PreserveRedirect to={metadataSections[section].settings} />}
        />
        <Route
          path={`metadata/${section}/history`}
          element={<PreserveRedirect to={metadataSections[section].history} />}
        />
        <Route
          path={`metadata/${section}/history/:id`}
          element={
            <LegacyParamRedirect
              build={(id) => `${metadataSections[section].history}/${encodeURIComponent(id)}`}
            />
          }
        />
      </React.Fragment>
    ))}
    <Route path="metadata/identification" element={<LegacyIdentificationRoot />} />
    <Route path="administration/security" element={<LegacySecuritySettings />} />
    <Route path="raw" element={<LegacyRawHistory />} />
    <Route path="metadata" element={<LegacyMetadata view="statistics" />} />
    <Route path="metadata/settings" element={<LegacyMetadata view="settings" />} />
    <Route path="metadata/history" element={<LegacyMetadata view="history" />} />
    <Route path="metadata/history/:id" element={<OperationDetailPage section="metadata" />} />
    <Route path="security" element={<LegacySecuritySettings />} />
    <Route path="secrets" element={<LegacySecuritySettings />} />
    <Route path="security/limits" element={<LegacySecurityLimits />} />
    <Route path="security/settings" element={<LegacySecurityLimits />} />
    <Route path="public-access/limits" element={<LegacyPublicLimits />} />
    <Route path="network/limits" element={<LegacyPublicLimits />} />
    <Route path="notifications" element={<LegacyActivity />} />
    <Route path="webhooks" element={<LegacyActivity />} />
    <Route path="import-settings" element={<LegacyImportSettings />} />
  </>
)
