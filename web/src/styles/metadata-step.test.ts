// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// WHERE THE METADATA STEP MAY BE USED.
//
// The type ladder ends in two metadata roles, both at the 12 px floor: `text-metadata` for
// metadata and `text-metadata-s` for counters and key hints. They are the quiet end of the
// ladder, and a size that small is only calm while it stays rare: the moment a sentence a
// person has to read is set in it, the console is dense in the wrong way. So the files that
// may use them are written down here, each with its reason. A new use is a row added in a
// review, never a class added in passing.
//
// Comments are stripped before the scan (the census's `stripComments`): the doc comments
// that explain the step quote its name.
/// <reference types="node" />
import { existsSync, readFileSync } from 'node:fs'
import { relative, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { HOLDS_EDITION_FOLDERS } from '@/test/edition-folders'
import { stripComments, walk } from '@/test/empty-state-census'

const SRC = resolve(__dirname, '..')

type Step = 'metadata' | 'metadata-s'

/** The files that may use a step, relative to `web/src`, with the steps and the reason. */
export const MAY_USE: Readonly<
  Record<string, { steps: readonly Step[]; why: string }>
> = {
  'components/ui/count-badge.tsx': {
    steps: ['metadata', 'metadata-s'],
    why: "a counter; the counter step in the rail's corner",
  },
  'components/ui/kbd.tsx': { steps: ['metadata-s'], why: 'a key hint' },
  'components/ui/command.tsx': {
    steps: ['metadata', 'metadata-s'],
    why: "the palette's key hints; its Enter key on an 18 px line",
  },
  'components/layout/sidebar.tsx': {
    steps: ['metadata'],
    why: "the phone bar's labels under their icons",
  },
  'components/layout/status-bar.tsx': {
    steps: ['metadata'],
    why: 'the status line: machine state out of the way, never content',
  },
  'components/layout/user-menu.tsx': {
    steps: ['metadata'],
    why: "the person's role under their name",
  },
  'components/layout/command-menu.tsx': {
    steps: ['metadata'],
    why: "a result's second line, and the key hints at the palette's foot",
  },
  'features/agentops/workspace-search.tsx': {
    steps: ['metadata'],
    why: "the key hints at the file search's foot",
  },
  'components/ui/mono-mark.tsx': {
    steps: ['metadata'],
    why: 'the letters in a 24 px and a 28 px mark',
  },
  'components/ui/avatar.tsx': {
    steps: ['metadata'],
    why: 'the initials in the small and the default avatar',
  },
  'components/layout/killswitch-status.tsx': {
    steps: ['metadata'],
    why: 'the one-line status chip',
  },
  'features/sessions/session-card.tsx': {
    steps: ['metadata'],
    why: "the card's secondary lines and its badges",
  },
  'features/sessions/delegated-inline.tsx': {
    steps: ['metadata'],
    why: "a delegated subagent's status and elapsed time beside its title",
  },
  'features/sessions/path-chip.tsx': {
    steps: ['metadata'],
    why: "a file's size under its path in the chip's tooltip",
  },
  'features/sessions/session-conversation.tsx': {
    steps: ['metadata'],
    why: "the time of day of a tool step's row",
  },
  'features/sessions/session-link-chip.tsx': {
    steps: ['metadata'],
    why: "a linked session's reference, tool and model, duration and branch",
  },
  'features/sessions/attribution-chip.tsx': {
    steps: ['metadata'],
    why: 'a chip naming where a session came from',
  },
  'features/sessions/sessions-workspace-view.tsx': {
    steps: ['metadata'],
    why: "a row's secondary line and its state badge",
  },
  'features/sessions/session-agent-tree.tsx': {
    steps: ['metadata'],
    why: "an agent's type pill and id line, and the tree's total line",
  },
  'features/sessions/conversation-work.tsx': {
    steps: ['metadata'],
    why: "the counters beside each glyph of a work row's strip",
  },
  'features/sessions/session-lineage.tsx': {
    steps: ['metadata'],
    why: "an agent card's figures (tool calls, time, tokens), the names of its facts and the lineage's total line",
  },
  'features/sessions/turn-checkpoints.tsx': {
    steps: ['metadata'],
    why: "a turn's number, time and files under its words, and its files' status",
  },
  'features/agentops/workspaces-panel.tsx': {
    steps: ['metadata'],
    why: 'a state badge',
  },
  'features/agentops/run-detail.tsx': {
    steps: ['metadata'],
    why: "a run's secondary lines and its state badge",
  },
  'features/agentops/workspace-file-viewer.tsx': {
    steps: ['metadata'],
    why: 'a state badge',
  },
  'features/agentops/host-tools-panel.tsx': {
    steps: ['metadata'],
    why: 'the notes under each host tool',
  },
  'features/agentops/bindings-table.tsx': {
    steps: ['metadata'],
    why: "a binding's secondary line",
  },
  'features/agentops/launch-readiness-panel.tsx': {
    steps: ['metadata'],
    why: 'the notes under each readiness check',
  },
  'features/governance/agent-risk-view.tsx': {
    steps: ['metadata'],
    why: 'the notes under each risk',
  },
  'features/sourcescope/bindings-tab.tsx': {
    steps: ['metadata'],
    why: 'an inline code token',
  },
  'features/sourcescope/resource-tree-picker.tsx': {
    steps: ['metadata'],
    why: 'the notes under the tree',
  },
  'features/home/now-queue.tsx': {
    steps: ['metadata-s'],
    why: 'the count beside the Needs you heading',
  },
  'features/api-playground/api-playground-view.tsx': {
    steps: ['metadata-s'],
    why: 'the response-history counter',
  },
  'features/api-playground/endpoint-tree.tsx': {
    steps: ['metadata'],
    why: 'the method and beta badges',
  },
  'features/api-playground/request-history.tsx': {
    steps: ['metadata'],
    why: 'the method label of a history row',
  },
  'features/health/incidents.tsx': {
    steps: ['metadata'],
    why: 'a warning badge beside an incident',
  },
  'features/health/dependency-map.tsx': {
    steps: ['metadata'],
    why: "the map's section label and its legend text",
  },
  'features/health/dependency-nodes.tsx': {
    steps: ['metadata'],
    why: "a node's caption and its status tag",
  },
  'features/health/reliability-timeline.tsx': {
    steps: ['metadata'],
    why: 'a warning badge on a timeline point',
  },
  'features/health/sla-gauge.tsx': {
    steps: ['metadata'],
    why: "the gauge's axis text",
  },
  'features/health/detail.tsx': {
    steps: ['metadata'],
    why: "the note under a check's detail",
  },
  'features/voice/components.tsx': {
    steps: ['metadata'],
    why: 'the secondary lines and labels of the voice settings',
  },
  'features/model-ops/shared.tsx': {
    steps: ['metadata'],
    why: 'section labels and code badges',
  },
  'features/model-ops/owned-models.tsx': {
    steps: ['metadata'],
    why: 'a code badge',
  },
  'features/model-ops/datasets.tsx': {
    steps: ['metadata'],
    why: 'a section label',
  },
  'features/model-ops/evidence.tsx': {
    steps: ['metadata'],
    why: 'a note in a panel',
  },
  'features/model-ops/admission.tsx': {
    steps: ['metadata'],
    why: 'a code badge',
  },
  'features/model-ops/deployments.tsx': {
    steps: ['metadata'],
    why: 'code badges, a danger label and a note',
  },
  'features/model-ops/finetune.tsx': {
    steps: ['metadata'],
    why: 'a code badge and notes',
  },
  'features/model-ops/documents.tsx': {
    steps: ['metadata'],
    why: "badges, a note and a document's raw text",
  },
  'features/compliance/components.tsx': {
    steps: ['metadata'],
    why: 'a code badge and a secondary line',
  },
  'features/protocol-bindings/composer-dialog.tsx': {
    steps: ['metadata'],
    why: "the draft's id line in the footer",
  },
  'features/models/gpai.tsx': {
    steps: ['metadata'],
    why: 'term labels in the description list',
  },
  'features/models/routing-tab.tsx': {
    steps: ['metadata'],
    why: "a term label on a routing policy's card",
  },
  'features/models/components.tsx': {
    steps: ['metadata'],
    why: 'the column heads of a compact grid',
  },
  'features/platforms/components.tsx': {
    steps: ['metadata'],
    why: 'the column heads of a compact grid',
  },
  'features/sandbox/components.tsx': {
    steps: ['metadata'],
    why: 'labels and secondary lines',
  },
  'features/shared/admission/verdict.tsx': {
    steps: ['metadata'],
    why: 'a code badge and a section label',
  },
  'features/capabilities/wiring-graph.tsx': {
    steps: ['metadata'],
    why: 'node captions',
  },
  'features/eventing/components.tsx': {
    steps: ['metadata'],
    why: "the term labels of an event's detail",
  },
  'features/observability/components.tsx': {
    steps: ['metadata'],
    why: 'a monospace secondary line',
  },
  'features/claude-policy/components.tsx': {
    steps: ['metadata'],
    why: 'the key of a managed setting beside its value',
  },
  'features/claude-policy/drift.tsx': {
    steps: ['metadata'],
    why: 'a code badge on a drift row',
  },
  'features/claude-policy/references.tsx': {
    steps: ['metadata'],
    why: "the badges beside a hook event's name",
  },
  'features/claude-policy/schema-form.tsx': {
    steps: ['metadata'],
    why: "a setting's badges and its reset link",
  },
  'features/rate-limits/components.tsx': {
    steps: ['metadata'],
    why: 'a workspace reference in a code face',
  },
}

/** A step name as a class: not part of a longer name, with or without a variant prefix. */
const STEP_CLASS = /(?<![\w-])text-(metadata-s|metadata)(?![\w-])/g

/** The steps a source file names as classes, comments aside. */
export function stepsUsed(source: string): Set<Step> {
  const found = new Set<Step>()
  for (const m of stripComments(source).matchAll(STEP_CLASS))
    found.add(m[1] as Step)
  return found
}

/** Raw sizes under 12 px, in px or rem (0.75rem is the floor): the values the two steps stand for. */
const RAW_SMALL =
  /text-\[(?:9|10|11)px\]|text-\[0?\.(?:[0-6]\d*|7(?:[0-4]\d*)?)rem\]/

/**
 * Raw sizes under 12 px still written as pixels, per file. There are none: every screen of the
 * console, Community and the ones above it, sets small text in the step. The map stays so a
 * file that is added here is a visible edit, and the lint rule (eslint-rules/no-small-text.js)
 * refuses the same classes at the source.
 */
const RAW_BELOW_12_BASELINE: Readonly<Record<string, number>> = {}

const sources = walk(SRC, ['.ts', '.tsx']).filter(
  (f) => !/\.test\.tsx?$/.test(f),
)

// The rows this tree is held to. The Community export withholds the folders placed above
// Community and keeps this list whole, so there a row whose file is absent is not read;
// where the tree holds those folders, every row is read and a row whose file is gone fails.
const HELD = Object.entries(MAY_USE).filter(
  ([rel]) => HOLDS_EDITION_FOLDERS || existsSync(resolve(SRC, rel)),
)

describe('the metadata step', () => {
  it('is used only by the files listed above, and only the step each is listed for', () => {
    const misuse: string[] = []
    for (const file of sources) {
      const rel = relative(SRC, file).split('\\').join('/')
      const used = stepsUsed(readFileSync(file, 'utf8'))
      if (used.size === 0) continue
      const allowed = MAY_USE[rel]?.steps ?? []
      for (const step of used)
        if (!allowed.includes(step)) misuse.push(`${rel}: text-${step}`)
    }
    expect(misuse).toEqual([])
  })

  it('is used by every file that lists it, so a row cannot outlive its use', () => {
    const missing: string[] = []
    for (const [rel, { steps }] of HELD) {
      const used = stepsUsed(readFileSync(resolve(SRC, rel), 'utf8'))
      for (const step of steps)
        if (!used.has(step)) missing.push(`${rel}: text-${step}`)
    }
    expect(missing).toEqual([])
  })

  it('keeps raw sizes under 12 px to the committed baseline, which only falls', () => {
    const over: string[] = []
    for (const file of sources) {
      const rel = relative(SRC, file).split('\\').join('/')
      const n = (
        stripComments(readFileSync(file, 'utf8')).match(
          new RegExp(RAW_SMALL.source, 'g'),
        ) ?? []
      ).length
      const allowed = RAW_BELOW_12_BASELINE[rel] ?? 0
      if (n > allowed) over.push(`${rel}: ${n} raw sizes, baseline ${allowed}`)
      if (n < allowed)
        over.push(`${rel}: ${n} raw sizes, lower the baseline from ${allowed}`)
    }
    expect(over).toEqual([])
  })

  it('is written as the step, not as the pixel size it stands for, in those files', () => {
    const raw = HELD.map(([rel]) => rel).filter((rel) =>
      RAW_SMALL.test(stripComments(readFileSync(resolve(SRC, rel), 'utf8'))),
    )
    expect(raw).toEqual([])
  })

  it('sets every Settings key hint through Kbd', () => {
    const source = readFileSync(resolve(SRC, 'app/pages/settings.tsx'), 'utf8')
    expect(source).not.toMatch(/<kbd\b/)
    // One: the keyboard section. The search moved to the sidebar's Settings list, which
    // draws it with no key hint.
    expect(source.match(/<Kbd\b/g)).toHaveLength(1)
  })

  it('sets the remaining count pills in the counter step', () => {
    for (const rel of ['features/api-playground/api-playground-view.tsx']) {
      const source = readFileSync(resolve(SRC, rel), 'utf8')
      expect(source, rel).toContain('text-metadata-s')
      expect(source, rel).not.toMatch(RAW_SMALL)
    }
  })

  it('sets no key cap and no counter in the machine face: neither is code', () => {
    for (const rel of [
      'components/ui/kbd.tsx',
      'components/ui/count-badge.tsx',
    ])
      expect(
        stripComments(readFileSync(resolve(SRC, rel), 'utf8')),
        rel,
      ).not.toMatch(/(?<![\w-])font-mono(?![\w-])/)
  })

  it('finds a use in code and ignores the prose that names it', () => {
    // The control positive: without it a scanner that matches nothing reads as clean.
    expect(
      stepsUsed(
        [
          '// the old text-metadata-s note',
          '/* and text-metadata here */',
          "const a = cn('md:text-metadata-s', 'text-metadata')",
          "const b = 'text-metadatafoo text-metadata-sx'",
        ].join('\n'),
      ),
    ).toEqual(new Set(['metadata-s', 'metadata']))
    expect(stepsUsed('// text-metadata only in a comment')).toEqual(new Set())
  })

  it('scans a real number of files, so an empty sweep cannot read as clean', () => {
    expect(sources.length).toBeGreaterThan(500)
  })
})
