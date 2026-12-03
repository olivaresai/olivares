// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { EditionNote } from '@/components/ui/edition-note'
import {
  EDITION_SLOTS,
  type TemplateLaunchInput,
  type TemplateLaunchControls,
} from '@/features/edition-slots'
import { useAuth } from '@/lib/auth/context'

export function TemplateEditionNote() {
  const { isSuperadmin } = useAuth()
  return (
    <EditionNote
      refusal={{
        capability: 'session-templates',
        edition: 'engineer',
        message: '',
      }}
      canAddLicense={isSuperadmin}
      whole
    />
  )
}

function useNoTemplates({
  selected,
}: TemplateLaunchInput): TemplateLaunchControls {
  const { can } = useAuth()
  return {
    fields: can('sessions:template:read') ? <TemplateEditionNote /> : null,
    ready: true,
    refused: !!selected,
    builtinAllowlist: false,
    builtinEdits: false,
  }
}

export function useTemplateLaunch(input: TemplateLaunchInput) {
  const useLaunch =
    EDITION_SLOTS.workspaceTemplates?.useLaunch ?? useNoTemplates
  return useLaunch(input)
}

function useNoStoredName() {
  return { data: undefined, isPending: false }
}

export function useStoredTemplateName(id?: string) {
  const useName =
    EDITION_SLOTS.workspaceTemplates?.useStoredName ?? useNoStoredName
  return useName(id)
}
