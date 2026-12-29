// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Where a long command wraps. A browser breaks a line after a hyphen («--data-» and «dir=…») and, when a word is
// longer than the line, at any letter («install.s» and «h»). In a block that wraps, a word that fits on the line
// of a small phone stays whole, and a longer one breaks after a slash. The text does not change, so neither does
// what a person selects or copies.
import { h } from '@astrojs/starlight/expressive-code/hast'

/** The characters that fit on a wrapped line of a screen 320 px wide. */
const LINE = 28
/** Between two names of a path or an address: not after the first slash of a path, nor inside «https://». */
const AFTER_SLASH = /(?<=[\w.)}>\]-]\/)(?=[\w.({<$*-])/u

/** The same text, as nodes that say where it may break. */
const withBreaks = (text) =>
  text.split(/(\s+)/).flatMap((word) =>
    (word.length > LINE ? word.split(AFTER_SLASH) : [word]).flatMap((part, i) => [
      ...(i ? [h('wbr')] : []),
      part.includes('-') && part.length <= LINE ? h('span.olv-word', part) : { type: 'text', value: part },
    ]),
  )

const markBreaks = (node) => {
  node.children = node.children?.flatMap((child) => {
    if (child.type === 'text') return withBreaks(child.value)
    markBreaks(child)
    return child
  })
}

export const codeBreaksPlugin = () => ({
  name: 'code-breaks',
  hooks: {
    postprocessRenderedLine: ({ codeBlock, line, renderData }) => {
      if (codeBlock.props.wrap && line.text.length > LINE) markBreaks(renderData.lineAst)
    },
  },
})
