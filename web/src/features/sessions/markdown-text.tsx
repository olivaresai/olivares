// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE ASSISTANT'S WORDS, PAINTED AS THE MARKDOWN THEY ARE. The reply is parsed into
// data (./markdown) and painted as elements: nothing here builds a string of HTML, so what
// the model says can never become markup. A link says where it goes (its title) and opens
// without the opener.
import { Fragment, memo, useMemo, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import {
  createConversationHrefResolver,
  FILE_LINK_PREFIX,
  parseMarkdown,
  type Block,
  type Inline,
  type HrefResolver,
} from './markdown'
import { CodeOrPath, FileLinkChip, usePathRoot } from './path-chip'
import { ReplyCode } from './reply-code'

interface MarkdownPresentation {
  renderLink?: (
    href: string,
    children: ReactNode,
    rawLabel?: string,
  ) => ReactNode
  /** Optional text transformer for bare inline tokens such as `osn_...` session refs. */
  renderText?: (text: string) => ReactNode
  /** A wiki is a document; replies keep their headings as bold lines. */
  headingOffset?: number
}

function inlinePlainText(nodes: readonly Inline[]): string {
  return nodes
    .map((n) =>
      typeof n === 'string'
        ? n
        : n.kind === 'code'
          ? n.text
          : inlinePlainText(n.children),
    )
    .join('')
}

function Inlines({
  nodes,
  renderLink,
  renderText,
}: { nodes: readonly Inline[] } & MarkdownPresentation): ReactNode {
  return nodes.map((node, i) => {
    if (typeof node === 'string') {
      return <Fragment key={i}>{renderText ? renderText(node) : node}</Fragment>
    }
    switch (node.kind) {
      case 'code':
        return (
          <CodeOrPath
            key={i}
            text={node.text}
            code={
              <code className="rounded-ctl bg-muted px-1 font-mono text-mono-s text-text">
                {node.text}
              </code>
            }
          />
        )
      case 'strong':
        return (
          <strong key={i} className="font-semibold">
            <Inlines
              nodes={node.children}
              renderLink={renderLink}
              renderText={renderText}
            />
          </strong>
        )
      case 'em':
        return (
          <em key={i}>
            <Inlines
              nodes={node.children}
              renderLink={renderLink}
              renderText={renderText}
            />
          </em>
        )
      case 'link': {
        const rawLabel = inlinePlainText(node.children)
        if (renderLink) {
          const custom = renderLink(
            node.href,
            <Inlines nodes={node.children} renderLink={renderLink} />,
            rawLabel,
          )
          if (custom !== null && custom !== undefined) {
            return <Fragment key={i}>{custom}</Fragment>
          }
        }
        if (node.href.startsWith(FILE_LINK_PREFIX)) {
          return <FileLinkChip key={i} href={node.href} labelText={rawLabel} />
        }
        return (
          <a
            key={i}
            href={node.href}
            title={node.href}
            target="_blank"
            rel="noopener noreferrer"
            className="text-text underline underline-offset-[3px] decoration-text-3 decoration-1 hover:decoration-text hover:decoration-2"
          >
            <Inlines nodes={node.children} />
          </a>
        )
      }
    }
  })
}

/** An item that is one paragraph reads as its words, without a paragraph box around them. */
function ListItem({
  blocks,
  ...presentation
}: { blocks: readonly Block[] } & MarkdownPresentation) {
  const only = blocks.length === 1 ? blocks[0] : undefined
  if (only?.kind === 'paragraph')
    return (
      <li>
        <Inlines nodes={only.inline} {...presentation} />
      </li>
    )
  return (
    <li>
      <Blocks blocks={blocks} gap="gap-1" {...presentation} />
    </li>
  )
}

/** Distinct typographic scale and top spacing for Markdown heading levels h1–h6. */
function headingScale(level: number): string {
  switch (level) {
    case 1:
      return 'mt-4 mb-1 first:mt-0 text-[1.25rem] leading-7 font-semibold tracking-[-0.015em] text-text'
    case 2:
      return 'mt-4 mb-1 first:mt-0 text-[1.125rem] leading-6 font-semibold tracking-[-0.01em] text-text'
    case 3:
      return 'mt-3.5 mb-0.5 first:mt-0 text-[1rem] leading-6 font-semibold text-text'
    default:
      return 'mt-3 mb-0.5 first:mt-0 text-body-l font-semibold text-text'
  }
}

function Blocks({
  blocks,
  gap = 'gap-2',
  ...presentation
}: {
  blocks: readonly Block[]
  gap?: string
} & MarkdownPresentation) {
  const { t } = useTranslation('common')
  return (
    <div className={`flex flex-col ${gap}`}>
      {blocks.map((block, i) => {
        switch (block.kind) {
          case 'paragraph':
            return (
              <p key={i} className="whitespace-pre-wrap">
                <Inlines nodes={block.inline} {...presentation} />
              </p>
            )
          case 'heading': {
            const cls = headingScale(block.level)
            if (presentation.headingOffset !== undefined) {
              const Heading =
                `h${Math.min(6, block.level + presentation.headingOffset)}` as 'h1'
              return (
                <Heading
                  key={i}
                  data-slot="md-heading"
                  data-level={block.level}
                  className={cls}
                >
                  <Inlines nodes={block.inline} {...presentation} />
                </Heading>
              )
            }
            // The transcript is not the page's outline, so reply headings stay <p>
            // to preserve page heading order while painting a clear visual scale.
            return (
              <p
                key={i}
                data-slot="md-heading"
                data-level={block.level}
                className={cls}
              >
                <Inlines nodes={block.inline} {...presentation} />
              </p>
            )
          }
          case 'code':
            // A code block copies its text exactly.
            return (
              <ReplyCode
                key={i}
                text={block.text}
                lang={block.lang}
                title={block.title}
              />
            )
          case 'quote':
            return (
              <blockquote
                key={i}
                className="m-0 border-l-2 border-line pl-3 text-text-2"
              >
                <Blocks blocks={block.blocks} gap="gap-1" {...presentation} />
              </blockquote>
            )
          case 'list': {
            const Tag = block.ordered ? 'ol' : 'ul'
            return (
              <Tag
                key={i}
                start={block.ordered ? block.start : undefined}
                className={`m-0 flex flex-col gap-1 pl-5 ${block.ordered ? 'list-decimal' : 'list-disc'}`}
              >
                {block.items.map((item, n) => (
                  <ListItem key={n} blocks={item} {...presentation} />
                ))}
              </Tag>
            )
          }
          case 'table':
            return (
              <div
                key={i}
                tabIndex={0}
                role="region"
                aria-label={t('table.label')}
                className="overflow-x-auto focus-ring"
              >
                <table className="w-full border-collapse text-caption">
                  <thead>
                    <tr>
                      {block.head.map((cell, c) => (
                        <th
                          key={c}
                          scope="col"
                          className="border-b border-line px-2 py-1 text-left font-medium"
                        >
                          <Inlines nodes={cell} {...presentation} />
                        </th>
                      ))}
                    </tr>
                  </thead>
                  <tbody>
                    {block.rows.map((row, r) => (
                      <tr key={r}>
                        {row.map((cell, c) => (
                          <td
                            key={c}
                            className="border-b border-line px-2 py-1 align-top"
                          >
                            <Inlines nodes={cell} {...presentation} />
                          </td>
                        ))}
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )
          case 'rule':
            return <hr key={i} className="m-0 border-line" />
        }
      })}
    </div>
  )
}

/** Re-parsed only when the words change: a long thread repaints on every frame. */
export const MarkdownText = memo(function MarkdownText({
  text,
  resolveHref,
  ...presentation
}: {
  text: string
  resolveHref?: HrefResolver
} & MarkdownPresentation) {
  const { root } = usePathRoot()
  const effectiveResolver = useMemo(
    () =>
      resolveHref ?? (root ? createConversationHrefResolver(root) : undefined),
    [resolveHref, root],
  )
  const blocks = useMemo(
    () => parseMarkdown(text, effectiveResolver),
    [text, effectiveResolver],
  )
  return <Blocks blocks={blocks} {...presentation} />
})
