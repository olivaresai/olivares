// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { ComponentType, ReactNode } from 'react'
import type { ConsoleLook } from '@/components/layout/console-look'
import type { WorkspaceDTO, ProviderProfileDTO } from '@/lib/api/sessions/types'
import type { LaunchIdentityExtension } from './agentops/launch-identity'
import type { RunOnExtension } from './agentops/run-on'
import type { ModelForExtension, PanelExtensions } from './panels'
import type { FeatureView } from './registry'

/** Build-time composition seam. The default console carries no extensions. */
export const FEATURE_EXTENSIONS: readonly FeatureView[] = Object.freeze([])

export const LAUNCH_IDENTITY_EXTENSION: LaunchIdentityExtension | undefined =
  undefined
export const RUN_ON_EXTENSION: RunOnExtension | undefined = undefined
/** The Business «For» column of Models › Available (CONCEPT §4.18): which groups a model is
 *  for. The licensed overlay supplies it; Community and Engineer have no such column. */
export const MODEL_FOR_EXTENSION: ModelForExtension | undefined = undefined
/** The monitoring notice of recorded privileged views (recording is Business, docs/editions.md). */
export const RECORDING_NOTICE_EXTENSION:
  ComponentType<{ namespace: string; fallback?: ReactNode }> | undefined =
  undefined
/** The look an administrator gives the console, where the edition lets them. */
export const CONSOLE_LOOK: ConsoleLook | undefined = undefined
/** Reviewed header absences for additional features, consumed by the action census. */
export const NO_VERB_EXTENSIONS: ReadonlyArray<{ dir: string; why: string }> =
  Object.freeze([])

/** Default-empty panels inside public pages (./panels). */
export const PANEL_EXTENSIONS: PanelExtensions = Object.freeze({
  identityTabs: Object.freeze([]),
  governanceTabs: Object.freeze([]),
  executiveRiskCards: Object.freeze([]),
  identityLoginCards: Object.freeze([]),
  identityStepUpMethods: Object.freeze([]),
  sessionPanels: Object.freeze([]),
  capabilitiesTabs: Object.freeze([]),
  complianceTabs: Object.freeze([]),
  reportingCards: Object.freeze([]),
  licenseCards: Object.freeze([]),
  scopesCards: Object.freeze([]),
})

/** Independent route and heading witnesses consumed by console qualification. */
export { EXTENSION_ROUTES } from './extension-routes.ts'

/** A build-time public page. Its requests still enforce their own server policy. */
export interface AnonymousFeatureView {
  readonly id: string
  /** Static absolute route path, mounted outside the authenticated app shell. */
  readonly path: string
  readonly element: () => ReactNode
  /** Optional sign-in link label, evaluated on render for the current language. */
  readonly loginLabel?: () => string
}

/** Default-empty anonymous routes and optional choices on the native login page. */
export const ANONYMOUS_FEATURE_EXTENSIONS: readonly AnonymousFeatureView[] =
  Object.freeze([])

/** Independent witnesses for anonymous route, capture and accessibility coverage. */
export { ANONYMOUS_EXTENSION_ROUTES } from './extension-routes.ts'

/** Optional edition metadata next to folder and provider names. */
export const WORKSPACE_METADATA:
  ((workspace: WorkspaceDTO) => ReactNode) | undefined = undefined
export const PROVIDER_PROFILE_METADATA:
  ((profile: ProviderProfileDTO) => ReactNode) | undefined = undefined
