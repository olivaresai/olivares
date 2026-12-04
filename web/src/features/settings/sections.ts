// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { TFunction } from 'i18next'
import {
  Archive,
  Blocks,
  Globe,
  Info,
  Bell,
  Keyboard,
  KeyRound,
  Mic,
  Package,
  Play,
  Server,
  Shield,
  SlidersHorizontal,
  UserRound,
  type LucideIcon,
} from 'lucide-react'
import { EDITION_SLOTS, type EditionSlots } from '@/features/edition-slots'
import {
  fold,
  viewById,
  type NavSearchEntry,
  type ViewGate,
} from '@/features/navigation/model'

export interface SettingsSection {
  id: string
  icon: LucideIcon
  adminOnly: boolean
  /** The console page this section hosts (a registry id): Settings shows that page's own
   * element inside itself, and offers the section only where the page opens. */
  view?: string
  /** The one permission the section needs, asked as a part of the Overview (the page every
   * person opens) so the production gate answers it, a switched-off module included. */
  requires?: string
  /** A console page (a registry id) whose sessions this section shows: offered only where
   * that page opens, without hosting it. */
  gate?: string
  /** The edition slot that fills this section (../edition-slots.ts): Settings offers the
   * section only where a folder of this console fills it. */
  slot?: keyof EditionSlots
}

/** Sections actually offered by Settings; the palette uses the same labels and gate. */
export const SETTINGS_SECTIONS = [
  // In the order of the three groups of the concept (§4.11), which the Settings list
  // draws (components/layout/settings-section-navigation.tsx) and the palette follows.
  // The person's own:
  { id: 'general', icon: SlidersHorizontal, adminOnly: false },
  // A person's own provider accounts (EDITIONS P1/P2): whoever may make one, a member
  // included, and nobody else.
  {
    id: 'accounts',
    icon: UserRound,
    adminOnly: false,
    requires: 'sessions:own-account:write',
  },
  { id: 'newSessions', icon: Play, adminOnly: false },
  { id: 'notifications', icon: Bell, adminOnly: false },
  { id: 'keyboard', icon: Keyboard, adminOnly: false },
  { id: 'dictation', icon: Mic, adminOnly: false, slot: 'dictation' },
  { id: 'permissions', icon: Shield, adminOnly: false },
  // Archived sessions: list, restore, delete (T3 Settings › Archive).
  { id: 'archive', icon: Archive, adminOnly: false, gate: 'sessions' },
  // This installation. Edition and the license (the License place until 0.7):
  { id: 'edition', icon: Package, adminOnly: false },
  { id: 'setup', icon: Play, adminOnly: false, view: 'onboarding' },
  // The module switches: a system administrator turns modules on and off here (ARCH C1).
  { id: 'modules', icon: Blocks, adminOnly: true },
  { id: 'signIn', icon: Shield, adminOnly: false },
  { id: 'about', icon: Info, adminOnly: false },
  // The plumbing only a system administrator runs:
  { id: 'serverAddress', icon: Globe, adminOnly: true },
  { id: 'sessionIdle', icon: Server, adminOnly: true },
  { id: 'tracing', icon: Server, adminOnly: true },
  { id: 'signing', icon: KeyRound, adminOnly: true, slot: 'ReportSigning' },
] as const satisfies readonly SettingsSection[]
export type SettingsSectionId = (typeof SETTINGS_SECTIONS)[number]['id']

/**
 * Sections that repeated a place of the sidebar (0.5 one navigation): AI tools, Files &
 * workspaces and Operations hold them now. An old `/settings?section=<id>` lands on the page
 * that holds it, with the rest of its query (the wizard's `add` and `returnTo`) and its hash.
 */
export { MOVED_SECTIONS } from './moved-sections'

const ALL_SECTIONS: readonly SettingsSection[] = SETTINGS_SECTIONS

/** What this person is offered: administrator sections for a system administrator, and a
 * hosted page only where it opens (the gate the sidebar uses, #474). */
export function settingsSections(
  isSuperadmin: boolean,
  navigable: ViewGate,
): readonly SettingsSection[] {
  return ALL_SECTIONS.filter((s) => {
    if (s.adminOnly && !isSuperadmin) return false
    const gate = s.gate ? viewById(s.gate) : undefined
    if (s.gate && !(gate && navigable(gate))) return false
    if (s.slot && !EDITION_SLOTS[s.slot]) return false
    if (s.requires) {
      const overview = viewById('home')
      return !!overview && navigable(overview, { requires: s.requires })
    }
    const view = s.view ? viewById(s.view) : undefined
    return !s.view || (view !== undefined && navigable(view))
  })
}

export function settingsSearchEntries(
  t: TFunction,
  isSuperadmin: boolean,
  navigable: ViewGate,
): NavSearchEntry[] {
  const context = t('settings:title')
  return settingsSections(isSuperadmin, navigable).map((s, order) => {
    const label = t(`settings:nav.${s.id}`)
    const path = `/settings?section=${s.id}`
    return {
      kind: 'settings',
      id: s.id,
      path,
      icon: s.icon,
      label,
      context,
      description: '',
      sectionId: s.id,
      order,
      haystack: {
        label: fold(label),
        // A section's former names (settings:aliases.<id>), in this language and in
        // English. The palette builds its haystack from eagerly loaded namespaces only,
        // so they live here, not in a feature bundle.
        aliases: [
          fold(t(`settings:nav.${s.id}`, { lng: 'en' })),
          fold(t(`settings:aliases.${s.id}`, { defaultValue: '' })),
          fold(t(`settings:aliases.${s.id}`, { lng: 'en', defaultValue: '' })),
        ].filter(Boolean),
        path: fold(path),
        context: [fold(context)],
        description: '',
      },
    }
  })
}
