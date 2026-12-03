// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The sessions API moved to lib/api/sessions/api.ts so that components, lib and
// stores can use it without importing a feature. This re-export keeps the old path
// working for one release (the Business overlay and anything written against it);
// the console itself imports the new path.
// By name, not `export *`: the DTO census (scripts/check-console-dto-census.py) refuses a star
// re-export of the API client, which would hand its http reach out under another name.
export {
  ACCOUNT_PAGE,
  PROFILE_PAGE,
  agentOpsApi,
  agentOpsKeys,
  engineToolsQuery,
  runAttachPath,
} from '@/lib/api/sessions/api'
export type {
  AccountListParams,
  AgentOpsReadScope,
  BindingListParams,
  EventListParams,
  FileListParams,
  ProfileListParams,
  RunListParams,
  WorkspaceListParams,
} from '@/lib/api/sessions/api'
