// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { PaidEdition } from '@/lib/api/errors'
import { FEATURE_EXTENSIONS } from './extensions'
import census from './route-census.json' with { type: 'json' }

/**
 * Whether this console is the Business console: it carries edition views. The one definition of
 * the build the console registers pages for (registry.tsx) and answers bookmarks for
 * (app/pages/not-found.tsx). The engine's own edition, which gates the requests a page makes, is
 * server-info's: lib/edition.ts.
 */
export const BUSINESS_BUILD = FEATURE_EXTENSIONS.length > 0

/** About Business: where Community points for what only Business includes. */
export const BUSINESS_URL = 'https://olivares.ai/business'

/** The census paths as patterns: a `$param` segment stands for any one segment. A Business
 * console serves them (or has a real 404 where it does not): only Community says "not here". */
const BUSINESS_PATTERNS = BUSINESS_BUILD
  ? []
  : census.business_paths.map(
      (path) => new RegExp(`^${path.replace(/\$\w+/g, '[^/]+')}$`, 'i'),
    )

/** True for a bookmark of a page this edition does not include (trailing slashes ignored). */
export function isBusinessOnlyPath(pathname: string): boolean {
  const path = pathname.replace(/\/+$/, '')
  return BUSINESS_PATTERNS.some((pattern) => pattern.test(path))
}

const pattern = (path: string) =>
  new RegExp(`^${path.replace(/\$\w+/g, '[^/]+')}$`, 'i')

/** The census's edition pages as patterns, each with the lowest edition that holds it. */
const EDITION_PATTERNS = Object.entries(
  census.edition_paths as Readonly<Record<string, PaidEdition>>,
).map(([path, edition]) => [pattern(path), edition] as const)

/**
 * Metadata for placed views whose folders the Community export withholds: path, minimum
 * edition, and stable capability key for EditionNote memory and localized fallback names.
 */
export interface EditionViewMeta {
  readonly id: string
  readonly path: string
  readonly minEdition: PaidEdition
  readonly capability?: string
}

const EDITION_VIEW_LIST: readonly EditionViewMeta[] = [
  {
    id: 'sessionsInWork',
    path: '/sessions/cockpit',
    minEdition: 'engineer',
    capability: 'session-cockpit',
  },
  {
    id: 'work',
    path: '/work',
    minEdition: 'engineer',
    capability: 'work-items',
  },
  {
    id: 'sessionSchedules',
    path: '/sessions/schedules',
    minEdition: 'engineer',
    capability: 'channels',
  },
  {
    id: 'sandbox',
    path: '/sandbox',
    minEdition: 'engineer',
    capability: 'sandbox',
  },
  { id: 'voice', path: '/voice', minEdition: 'engineer', capability: 'voice' },
  {
    id: 'inventory',
    path: '/inventory',
    minEdition: 'engineer',
    capability: 'inventory',
  },
  {
    id: 'models',
    path: '/models',
    minEdition: 'engineer',
    capability: 'models',
  },
  {
    id: 'capabilities',
    path: '/capabilities',
    minEdition: 'engineer',
    capability: 'capabilities',
  },
  {
    id: 'knowledge',
    path: '/knowledge',
    minEdition: 'engineer',
    capability: 'knowledge',
  },
  {
    id: 'modelOps',
    path: '/model-operations',
    minEdition: 'engineer',
    capability: 'models',
  },
  {
    id: 'platforms',
    path: '/platforms',
    minEdition: 'engineer',
    capability: 'models',
  },
  {
    id: 'rateLimits',
    path: '/rate-limits',
    minEdition: 'engineer',
    capability: 'models',
  },
  {
    id: 'agentArtifacts',
    path: '/agent-artifacts',
    minEdition: 'engineer',
    capability: 'models',
  },
  {
    id: 'catalog',
    path: '/catalog',
    minEdition: 'business',
    capability: 'catalog',
  },
  {
    id: 'claudePolicy',
    path: '/claude-policy',
    minEdition: 'engineer',
    capability: 'claude-policy',
  },
  { id: 'usage', path: '/usage', minEdition: 'engineer', capability: 'usage' },
  {
    id: 'adoption',
    path: '/adoption',
    minEdition: 'business',
    capability: 'adoption',
  },
  {
    id: 'accessMap',
    path: '/access-map',
    minEdition: 'engineer',
    capability: 'accessmap',
  },
  { id: 'evals', path: '/evals', minEdition: 'engineer', capability: 'evals' },
  {
    id: 'observability',
    path: '/observability',
    minEdition: 'engineer',
    capability: 'observability',
  },
  {
    id: 'retention',
    path: '/retention',
    minEdition: 'business',
    capability: 'compliance',
  },
  {
    id: 'reach',
    path: '/reach',
    minEdition: 'engineer',
    capability: 'accessmap',
  },
  {
    id: 'health',
    path: '/health',
    minEdition: 'engineer',
    capability: 'health',
  },
  {
    id: 'eventing',
    path: '/eventing',
    minEdition: 'engineer',
    capability: 'eventing',
  },
  {
    id: 'alerting',
    path: '/alerting',
    minEdition: 'engineer',
    capability: 'notify',
  },
  {
    id: 'inferenceProxy',
    path: '/inference-proxy',
    minEdition: 'engineer',
    capability: 'inferenceproxy',
  },
  {
    id: 'communications',
    path: '/communications',
    minEdition: 'engineer',
    capability: 'channels',
  },
  {
    id: 'communicationsInbox',
    path: '/communications/inbox',
    minEdition: 'engineer',
    capability: 'channels',
  },
  {
    id: 'communicationsNew',
    path: '/communications/new',
    minEdition: 'engineer',
    capability: 'channels',
  },
  {
    id: 'communicationsHandoffs',
    path: '/communications/handoffs',
    minEdition: 'engineer',
    capability: 'channels',
  },
  {
    id: 'communicationsAdministration',
    path: '/communications/administration',
    minEdition: 'engineer',
    capability: 'channels',
  },
  {
    id: 'protocolBindings',
    path: '/communications/protocol-bindings',
    minEdition: 'engineer',
    capability: 'channels',
  },
  {
    id: 'routinePolicies',
    path: '/routine-policies',
    minEdition: 'engineer',
    capability: 'routine-policies',
  },
  {
    id: 'sourceDiff',
    path: '/console/sources/diff',
    minEdition: 'engineer',
    capability: 'sourcescope',
  },
  {
    id: 'dashboards',
    path: '/dashboards',
    minEdition: 'business',
    capability: 'reporting',
  },
  {
    id: 'storedBudgets',
    path: '/stored-budgets',
    minEdition: 'business',
    capability: 'finops',
  },
  {
    id: 'security',
    path: '/security',
    minEdition: 'engineer',
    capability: 'security',
  },
  {
    id: 'agentcoreExport',
    path: '/agentcore-export',
    minEdition: 'business',
    capability: 'agentcore-export',
  },
  {
    id: 'workspace-templates',
    path: '/workspace-templates',
    minEdition: 'engineer',
    capability: 'session-templates',
  },
]

const EDITION_VIEWS_BY_ID: Readonly<Record<string, EditionViewMeta>> =
  Object.fromEntries(EDITION_VIEW_LIST.map((v) => [v.id, v]))

const EDITION_VIEWS_BY_PATH: Readonly<Record<string, EditionViewMeta>> =
  Object.fromEntries(EDITION_VIEW_LIST.map((v) => [v.path.toLowerCase(), v]))

/** Metadata for a placed view whose folder may be withheld in the Community build. */
export function withheldEditionView(id: string): EditionViewMeta | undefined {
  return EDITION_VIEWS_BY_ID[id]
}

/**
 * The edition a bookmark names when this console mounts no page there: a page of a console
 * folder placed above Community (route-census.json `edition_paths`), or a Business page
 * (`business_paths`, in Community). A tree that holds the folder mounts its page, so the
 * router answers it before any not-found reads this; trailing slashes are ignored.
 */
export function editionOfPath(pathname: string): PaidEdition | undefined {
  if (isBusinessOnlyPath(pathname)) return 'business'
  const path = pathname.replace(/\/+$/, '')
  return EDITION_PATTERNS.find(([regex]) => regex.test(path))?.[1]
}

/** Edition, capability memory key, and optional view id for an unmounted edition path. */
export function editionPageInfo(pathname: string):
  | {
      edition: PaidEdition
      capability: string
      viewId?: string
    }
  | undefined {
  const path = pathname.replace(/\/+$/, '')
  const meta = EDITION_VIEWS_BY_PATH[path.toLowerCase()]
  if (meta) {
    return {
      edition: meta.minEdition,
      capability: meta.capability ?? meta.id,
      viewId: meta.id,
    }
  }
  const edition = editionOfPath(pathname)
  if (!edition) return undefined
  return { edition, capability: `path:${path.toLowerCase()}` }
}
