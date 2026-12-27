// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE SUPPLY CHAIN FIGURES AND ITS COMPONENTS TABLE: every component this installation runs
// (the engine, the connectors it embeds, the tools a session runs and the organization's MCP
// servers), each with the engine's verdict on its installed signed evidence (GET
// /v1/attestation/components). The console verifies nothing itself and claims nothing the
// engine did not verify: a component whose evidence was not read, could not be verified or
// did not match says so, and only verified records count in the figures. An unread
// vulnerability scan is never a zero. The engine leaves the MCP servers out for a person
// placed in a department, and the figure's caption says what it counts.
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { MetricStat, StatGrid } from '@/components/ui/figures'
import { XScroll } from '@/components/data/scroll-edges'
import { StaticTable } from '@/components/data/static-table'
import { useAuth } from '@/lib/auth/context'
import { localeTag } from '@/lib/i18n'
import { attestationApi, attestationKeys } from './api'
import type { ComponentEvidence, EvidenceComponent } from './types'

const VERIFIED = new Set(['verified_rehearsal', 'verified_production'])

// A verified verdict counts only with its observations, the scan's severities among them: a
// record without them is nothing the figures can say.
const isVerified = (c: EvidenceComponent) =>
  VERIFIED.has(c.status) && !!c.observations?.severity

/** The engine's read of every component, where the person may read it. */
export function SupplyChain() {
  const { t } = useTranslation('attestation')
  const { activeTenant, can, confinedWorkspace } = useAuth()
  // The page's own permission: whoever can open the page reads its table.
  const canRead = can('observability:attestation:read')
  const query = useQuery({
    queryKey: attestationKeys.components(activeTenant),
    queryFn: ({ signal }) => attestationApi.components(signal),
    enabled: canRead && !!activeTenant,
  })
  if (!canRead) return null
  if (query.isError)
    return (
      <QueryErrorState
        error={query.error}
        retry={() => void query.refetch()}
        subject={t('supply.table.label')}
      />
    )
  if (!query.data) return null
  return <SupplySummary data={query.data} department={!!confinedWorkspace} />
}

export function SupplySummary({
  data,
  department = false,
}: {
  data: ComponentEvidence
  /** The reader is placed in a department: the answer leaves the MCP servers out. */
  department?: boolean
}) {
  const { t, i18n } = useTranslation('attestation')
  // An answer missing its list or its trust (a proxy's page, an older engine) renders as
  // nothing read and no trust established, never as a crash of the page.
  const rows: EvidenceComponent[] = Array.isArray(data?.components)
    ? data.components
    : []
  const trust = data?.trust
  const verified = rows.filter(isVerified)
  const total = rows.length
  const notRead = t('supply.notRead')
  const ofTotal = (n: number) => t('supply.figures.of', { n, total })
  const sum = (level: 'critical' | 'high' | 'medium' | 'low' | 'unknown') =>
    verified.reduce((acc, c) => acc + (c.observations?.severity[level] ?? 0), 0)
  const severity = {
    critical: sum('critical'),
    high: sum('high'),
    medium: sum('medium'),
    low: sum('low'),
    unknown: sum('unknown'),
  }
  // The figure is the count of verified findings; the breakdown by severity is its caption, as
  // a sentence of five severities does not fit a figure's cell in every language.
  const findings = Object.values(severity).reduce((acc, n) => acc + n, 0)
  const scanned =
    verified.length < total
      ? t('supply.figures.scanned', { n: verified.length, total })
      : null
  return (
    <div data-slot="supply-summary" className="flex flex-col gap-4">
      <StatGrid>
        <MetricStat
          label={t('supply.figures.components')}
          value={String(total)}
          caption={t(
            department
              ? 'supply.figures.componentsCaptionDepartment'
              : 'supply.figures.componentsCaption',
          )}
        />
        <MetricStat
          label={t('supply.figures.signature')}
          value={ofTotal(verified.length)}
          caption={
            trust?.established
              ? t(`supply.channel.${trust.release?.channel ?? 'production'}`)
              : t('supply.trustMissing', {
                  reason: t(
                    `supply.reason.${trust?.reason ?? 'trust_unavailable'}`,
                  ),
                })
          }
        />
        <MetricStat
          label={t('supply.figures.sbom')}
          value={verified.length ? ofTotal(verified.length) : '—'}
          caption={verified.length ? undefined : notRead}
        />
        <MetricStat
          label={t('supply.figures.vulnerabilities')}
          value={verified.length ? String(findings) : '—'}
          caption={
            verified.length ? (
              <span className="flex flex-col">
                <span data-slot="supply-severity">
                  {t('supply.severity', severity)}
                </span>
                {scanned ? <span>{scanned}</span> : null}
              </span>
            ) : (
              (scanned ?? undefined)
            )
          }
        />
      </StatGrid>
      <XScroll
        className="rounded-card border border-line"
        accessibleLabel={t('supply.table.label')}
        contentKey={rows.length}
      >
        <StaticTable oneLine aria-label={t('supply.table.label')}>
          <thead>
            <tr>
              <th scope="col">{t('supply.table.component')}</th>
              <th scope="col">{t('supply.table.version')}</th>
              <th scope="col">{t('supply.table.origin')}</th>
              <th scope="col">{t('supply.table.signature')}</th>
              <th scope="col">{t('supply.table.provenance')}</th>
              <th scope="col">{t('supply.table.sbom')}</th>
              <th scope="col">{t('supply.table.vulnerabilities')}</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((c) => {
              const obs = isVerified(c) ? c.observations : null
              return (
                <tr key={`${c.kind}:${c.id}`} data-status={c.status}>
                  <th scope="row">
                    <span className="flex flex-col">
                      <span>{c.name}</span>
                      <span className="text-caption text-text-2">
                        {t(`supply.kind.${c.kind}`)}
                      </span>
                    </span>
                  </th>
                  <td className="font-mono">
                    {obs?.component_version ?? c.version ?? '—'}
                  </td>
                  <td className="break-all">{obs?.origin ?? '—'}</td>
                  <td>
                    <span className="flex flex-col">
                      <span>{t(`supply.status.${c.status}`)}</span>
                      {c.reason !== 'ok' ? (
                        <span className="text-caption text-text-2">
                          {t(`supply.reason.${c.reason}`)}
                        </span>
                      ) : null}
                    </span>
                  </td>
                  <td>
                    {obs ? t('supply.table.provenanceAttested') : notRead}
                  </td>
                  <td>
                    {obs
                      ? t('supply.table.sbomPackages', {
                          format: obs.sbom_format,
                          count: obs.sbom_packages,
                        })
                      : notRead}
                  </td>
                  <td>
                    {obs ? (
                      <span className="flex flex-col">
                        <span>
                          {t('supply.severity', {
                            critical: obs.severity.critical,
                            high: obs.severity.high,
                            medium: obs.severity.medium,
                            low: obs.severity.low,
                            unknown: obs.severity.unknown,
                          })}
                        </span>
                        <span className="text-caption text-text-2">
                          {t('supply.scannedAt', {
                            scanner: obs.scanner,
                            at: new Date(obs.scanned_at).toLocaleString(
                              localeTag(i18n.language),
                            ),
                          })}
                        </span>
                      </span>
                    ) : (
                      notRead
                    )}
                  </td>
                </tr>
              )
            })}
          </tbody>
        </StaticTable>
      </XScroll>
    </div>
  )
}
