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
  Palette,
  Play,
  Server,
  Shield,
  SlidersHorizontal,
  UserRound,
  type LucideIcon,
} from 'lucide-react'
import { EDITION_SLOTS, type EditionSlots } from '@/features/edition-slots'
import { CONSOLE_ENTRIES } from '@/features/module-spec.gen'
import {
  fold,
  viewById,
  type GatedSection,
  type NavSearchEntry,
  type ViewGate,
} from '@/features/navigation/model'
import { KEYBINDINGS } from '@/lib/keybindings/table'

/** The groups of the Settings list (CONCEPT §4.11): what is the person's own and changes every
 * day, what this installation is, and the plumbing only a system administrator runs. */
export const SETTINGS_GROUPS = ['you', 'installation', 'admin'] as const

export interface SettingsSection {
  id: string
  icon: LucideIcon
  adminOnly: boolean
  group: (typeof SETTINGS_GROUPS)[number]
  /** The names of the settings it holds, as i18n keys: a search finds the section by them. Only
   * names every person offered the section can read there. */
  names?: readonly string[]
  /** The console page this section hosts (a registry id): Settings shows that page's own
   * element inside itself, and offers the section only where the page opens. */
  view?: string
  /** What opens the section, any one of them, each asked as a part of the Overview (the page
   * every person opens) so the production gate answers it, a switched-off module included.
   * Each is written whole: scripts/check-console-perms.mjs reads the permission there. */
  requires?: readonly GatedSection[]
  /** A console page (a registry id) whose sessions this section shows: offered only where
   * that page opens, without hosting it. */
  gate?: string
  /** The edition slot that fills this section (../edition-slots.ts): Settings offers the
   * section only where a folder of this console fills it. */
  slot?: keyof EditionSlots
}

/** Sections actually offered by Settings; the palette uses the same labels and gate. */
export const SETTINGS_SECTIONS = [
  // The person's own, first: what is changed every day.
  { id: 'general', icon: SlidersHorizontal, adminOnly: false, group: 'you' },
  // A person's own provider accounts and vendor keys: whoever may keep either, a member
  // included, and nobody else. One confined to a department keeps keys and no account.
  {
    id: 'accounts',
    icon: UserRound,
    adminOnly: false,
    group: 'you',
    requires: [
      { requires: 'sessions:own-account:write' },
      { requires: 'sessions:own-vendor-key:write' },
    ],
  },
  {
    id: 'newSessions',
    icon: Play,
    adminOnly: false,
    group: 'you',
    names: [
      'settings:newSessions.tool',
      'settings:newSessions.account',
      'settings:newSessions.model',
      'settings:newSessions.effort',
      'settings:newSessions.folder',
      'settings:newSessions.permission',
      'settings:newSessions.worktree',
    ],
  },
  {
    id: 'notifications',
    icon: Bell,
    adminOnly: false,
    group: 'you',
    names: [
      'settings:notificationEvents.needsYou',
      'settings:notificationEvents.finished',
      'settings:notificationEvents.failed',
      'settings:notificationEvents.email',
      'settings:quietHours.title',
      'settings:quietHours.timeZone',
    ],
  },
  {
    id: 'keyboard',
    icon: Keyboard,
    adminOnly: false,
    group: 'you',
    names: [
      ...new Set(KEYBINDINGS.map((r) => `common:keys.command.${r.command}`)),
    ],
  },
  {
    id: 'dictation',
    icon: Mic,
    adminOnly: false,
    group: 'you',
    slot: 'dictation',
  },
  {
    id: 'permissions',
    icon: Shield,
    adminOnly: false,
    group: 'you',
    names: ['settings:permissions.chooseLabel', 'settings:permissions.caption'],
  },
  // Archived sessions: list, restore, delete (T3 Settings › Archive).
  {
    id: 'archive',
    icon: Archive,
    adminOnly: false,
    group: 'you',
    gate: 'sessions',
  },
  // This installation. Edition and the license (the License place until 0.7):
  {
    id: 'edition',
    icon: Package,
    adminOnly: false,
    group: 'installation',
    names: ['console:license.title'],
  },
  {
    id: 'setup',
    icon: Play,
    adminOnly: false,
    group: 'installation',
    view: 'onboarding',
  },
  // The module switches: a system administrator turns modules on and off here (ARCH C1).
  {
    id: 'modules',
    icon: Blocks,
    adminOnly: true,
    group: 'installation',
    names: Object.keys(CONSOLE_ENTRIES).map(
      (id) => `settings:modules.names.${id}`,
    ),
  },
  {
    id: 'signIn',
    icon: Shield,
    adminOnly: false,
    group: 'installation',
    names: [
      'settings:signIn.password',
      'settings:signIn.ssoName',
      'settings:signIn.passkeys',
      'settings:signIn.oneTimeCodes',
      'settings:signIn.session',
      'identity:stepUpPolicy.title',
    ],
  },
  {
    id: 'about',
    icon: Info,
    adminOnly: false,
    group: 'installation',
    names: [
      'settings:about.version',
      'settings:about.engine',
      'settings:about.displayName',
      'settings:about.email',
      'settings:about.role',
      'settings:about.memberships',
      'settings:about.actor',
      'settings:about.thirdParty',
    ],
  },
  // The plumbing only a system administrator runs:
  {
    id: 'serverAddress',
    icon: Globe,
    adminOnly: true,
    group: 'admin',
    names: [
      'serverTrust:address.label',
      'serverTrust:port.title',
      'serverTrust:certificate.title',
      'serverTrust:acme.title',
    ],
  },
  {
    id: 'sessionIdle',
    icon: Server,
    adminOnly: true,
    group: 'admin',
    names: ['settings:sessionIdle.stop', 'settings:sessionIdle.minutes'],
  },
  {
    id: 'tracing',
    icon: Server,
    adminOnly: true,
    group: 'admin',
    names: [
      'settings:tracing.enabled',
      'settings:tracing.endpoint',
      'settings:tracing.protocol',
      'settings:tracing.sampleRatio',
      'settings:tracing.serviceName',
      'settings:tracing.insecure',
      'settings:tracing.compat',
    ],
  },
  {
    id: 'signing',
    icon: KeyRound,
    adminOnly: true,
    group: 'admin',
    slot: 'ReportSigning',
    names: [
      'settings:signing.source.label',
      'settings:signing.keyId',
      'settings:signing.publicKey',
    ],
  },
  {
    id: 'consoleAppearance',
    icon: Palette,
    adminOnly: true,
    group: 'admin',
    slot: 'consoleAppearance',
    // The words of its settings come with the section itself.
    get names() {
      return EDITION_SLOTS.consoleAppearance?.names
    },
  },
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
 * hosted page only where it opens (the gate the sidebar uses,).*/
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
      return !!overview && s.requires.some((part) => navigable(overview, part))
    }
    const view = s.view ? viewById(s.view) : undefined
    return !s.view || (view !== undefined && navigable(view))
  })
}

/**
 * The offered sections a search finds, each with the settings in it whose name matched. A section
 * answers to its own name, to the ones it had before (settings:aliases.<id>) and to the names of
 * its settings, in this language and in English, without accents.
 */
export function findSections(
  t: TFunction,
  offered: readonly SettingsSection[],
  query: string,
): { section: SettingsSection; settings: string[] }[] {
  const q = fold(query.trim())
  if (!q) return []
  const says = (key: string) =>
    [t(key, { defaultValue: '' }), t(key, { defaultValue: '', lng: 'en' })]
      .map(fold)
      .some((name) => name.includes(q))
  return offered.flatMap((section) => {
    const settings = (section.names ?? []).filter(says).map((key) => t(key))
    return settings.length > 0 ||
      says(`settings:nav.${section.id}`) ||
      says(`settings:aliases.${section.id}`)
      ? [{ section, settings }]
      : []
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
