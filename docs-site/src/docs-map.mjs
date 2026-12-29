// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// What the home page points to, in every language. A link takes its text from the localized sidebar, so a page
// that is renamed or removed there changes here too, or stops the build.

import { SIDEBAR_LABELS } from './sidebar-i18n.mjs'
import { PUBLISHED_LOCALES } from './site-locales.mjs'

/** The commands of the first step of the quickstart. scripts/check-home.test.mjs compares the two. */
export const INSTALL_COMMANDS = [
  'curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh',
  'sudo olivares first-boot --data-dir=/var/lib/olivares --new-token',
]

/** The other ways to install, below the commands. */
export const OTHER_INSTALLS = [
  'how-to/install-from-packages',
  'how-to/docker-deployment',
  'how-to/install-on-windows',
  'how-to/install-from-homebrew',
  'how-to/air-gap-install',
]

/** The groups of the map. `label` is the English label of the sidebar; `index` is the page of the whole section. */
export const DOCS_MAP = [
  {
    label: 'Start here',
    index: 'start',
    pages: [
      'start/what-is-olivares-ai',
      'start/quickstart',
      'tutorials/zero-to-graph',
      'start/paths-by-role',
      'start/honesty-and-limits',
    ],
  },
  {
    label: 'Install & operate',
    pages: [
      'how-to/first-hour',
      'how-to/install-on-your-network',
      'how-to/upgrade-and-rollback',
      'how-to/backup-and-restore',
      'how-to/troubleshooting',
    ],
  },
  {
    label: 'Connect & observe',
    pages: [
      'how-to/connect-claude-code',
      'how-to/run-claude-code-with-olivares',
      'how-to/add-a-provider',
      'how-to/operate-provider-sessions',
      'how-to/monitor-with-prometheus',
    ],
  },
  {
    label: 'Govern & build',
    pages: [
      'how-to/govern-and-approve',
      'how-to/security-hardening',
      'how-to/use-the-client-sdks',
      'how-to/build-a-connector',
    ],
  },
  {
    label: 'Reference',
    index: 'reference',
    pages: [
      'reference/supported-tools',
      'reference/cli',
      'reference/configuration',
      'reference/permission-modes',
      'reference/network-destinations',
    ],
  },
  {
    label: 'Explanation',
    index: 'explanation',
    pages: [
      'explanation/architecture/overview',
      'explanation/security/security-model',
      'explanation/the-server-for-the-sysadmin',
      'explanation/open-core-and-licensing',
    ],
  },
]

const LOCALE = new RegExp(`^/(?:${PUBLISHED_LOCALES.join('|')})(?=/|$)`)
const slugOf = (href) => href.replace(LOCALE, '').replace(/^\/|\/$/g, '')

/** Finds a page of the sidebar by its slug and returns its localized label and address. */
export function sidebarLinks(sidebar) {
  const links = new Map()
  const read = (entries) => {
    for (const entry of entries) {
      if (entry.type === 'group') read(entry.entries)
      else if (!links.has(slugOf(entry.href))) links.set(slugOf(entry.href), { label: entry.label, href: entry.href })
    }
  }
  read(sidebar)
  return (slug) => {
    const link = links.get(slug)
    if (!link) throw new Error(`docs-map: "${slug}" is not in the sidebar`)
    return link
  }
}

/** The sidebar's own translation of a label, or the English one. */
export const sidebarLabel = (label, lang) => SIDEBAR_LABELS[label]?.[lang] ?? label

/** The labels of the groups that hold the current page, from the outside in. */
export function groupsOf(sidebar) {
  for (const entry of sidebar) {
    if (entry.type !== 'group') {
      if (entry.isCurrent) return []
      continue
    }
    const below = groupsOf(entry.entries)
    if (below) return [entry.label, ...below]
  }
  return null
}
