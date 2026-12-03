// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import {
  Database,
  File,
  FileArchive,
  FileBraces,
  FileCode,
  FileCog,
  FileImage,
  FileSpreadsheet,
  FileText,
  type LucideIcon,
} from 'lucide-react'
import { createElement, type ComponentProps, type ReactElement } from 'react'
import { cn } from '@/lib/utils'

export type FileTypeKind =
  | 'react'
  | 'typescript'
  | 'javascript'
  | 'go'
  | 'python'
  | 'rust'
  | 'markdown'
  | 'diff'
  | 'table'
  | 'json'
  | 'config'
  | 'shell'
  | 'sql'
  | 'css'
  | 'html'
  | 'code'
  | 'image'
  | 'archive'
  | 'text'
  | 'file'

const EXTENSION_GROUPS: ReadonlyArray<[FileTypeKind, string]> = [
  ['react', 'tsx jsx'],
  ['typescript', 'ts mts cts'],
  ['javascript', 'js mjs cjs'],
  ['go', 'go'],
  ['python', 'py pyi pyw'],
  ['rust', 'rs'],
  ['markdown', 'md mdx markdown'],
  ['diff', 'patch diff'],
  ['table', 'csv tsv xls xlsx ods'],
  ['json', 'json jsonc json5 jsonl ndjson'],
  [
    'config',
    'yaml yml toml ini conf cfg env lock gitignore dockerignore editorconfig',
  ],
  ['shell', 'sh bash zsh fish ps1'],
  ['sql', 'sql'],
  ['css', 'css scss sass less'],
  ['html', 'html htm xml vue svelte'],
  [
    'code',
    'java kt kts c h cc cpp hpp hxx cs rb php swift scala lua zig ex exs',
  ],
  ['image', 'png jpg jpeg gif svg webp ico avif bmp'],
  ['archive', 'zip tar gz tgz bz2 xz zst 7z rar'],
  ['text', 'txt rst adoc log'],
]

const BY_EXTENSION = new Map<string, FileTypeKind>(
  EXTENSION_GROUPS.flatMap(([kind, exts]) =>
    exts.split(' ').map((ext) => [ext, kind] as const),
  ),
)

const SPECIAL_NAMES = new Map<string, FileTypeKind>([
  ['dockerfile', 'config'],
  ['makefile', 'shell'],
  ['gnumakefile', 'shell'],
  ['justfile', 'shell'],
  ['taskfile', 'config'],
  ['go.mod', 'go'],
  ['go.sum', 'go'],
  ['cargo.toml', 'rust'],
  ['cargo.lock', 'rust'],
  ['package.json', 'json'],
  ['tsconfig.json', 'typescript'],
  ['license', 'text'],
  ['copying', 'text'],
  ['notice', 'text'],
])

/** Resolves the semantic file family from a filename or path. */
export function fileTypeKind(path: string): FileTypeKind {
  const clean = path.replace(/\/+$/, '')
  const name = clean.slice(clean.lastIndexOf('/') + 1).toLowerCase()
  const special = SPECIAL_NAMES.get(name)
  if (special) return special
  if (/^\.env(?:\..+)?$/.test(name)) return 'config'
  const dot = name.lastIndexOf('.')
  // A dotfile (.env, .gitignore) is named by what follows its dot.
  return (dot >= 0 && BY_EXTENSION.get(name.slice(dot + 1))) || 'file'
}

/** Semantic token ink per file family — 100% DTCG tokens, zero raw colors, zero brand orange. */
const KIND_TONE: Record<FileTypeKind, string> = {
  react: 'text-account-blue',
  typescript: 'text-info',
  javascript: 'text-account-amber',
  go: 'text-account-teal',
  python: 'text-account-green',
  rust: 'text-account-red',
  markdown: 'text-info',
  diff: 'text-text-2',
  table: 'text-ok',
  json: 'text-account-amber',
  config: 'text-account-purple',
  shell: 'text-ok',
  sql: 'text-account-purple',
  css: 'text-account-blue',
  html: 'text-account-pink',
  code: 'text-text-2',
  image: 'text-account-pink',
  archive: 'text-text-2',
  text: 'text-text-3',
  file: 'text-text-3',
}

const SIZE_CLASS = {
  xs: 'size-3',
  sm: 'size-3.5',
  md: 'size-4',
} as const

const LUCIDE_BY_KIND: Partial<Record<FileTypeKind, LucideIcon>> = {
  table: FileSpreadsheet,
  json: FileBraces,
  config: FileCog,
  sql: Database,
  code: FileCode,
  image: FileImage,
  archive: FileArchive,
  text: FileText,
  file: File,
}

function CustomFileGlyph({
  kind,
  className,
}: {
  kind: FileTypeKind
  className: string
}): ReactElement {
  const baseProps = {
    viewBox: '0 0 16 16',
    fill: 'none',
    'aria-hidden': true as const,
    'data-file-kind': kind,
    className,
  }
  switch (kind) {
    case 'react':
      return (
        <svg {...baseProps}>
          <circle cx="8" cy="8" r="1.4" fill="currentColor" />
          <ellipse
            cx="8"
            cy="8"
            rx="6.2"
            ry="2.5"
            stroke="currentColor"
            strokeWidth="1.2"
          />
          <ellipse
            cx="8"
            cy="8"
            rx="6.2"
            ry="2.5"
            transform="rotate(60 8 8)"
            stroke="currentColor"
            strokeWidth="1.2"
          />
          <ellipse
            cx="8"
            cy="8"
            rx="6.2"
            ry="2.5"
            transform="rotate(120 8 8)"
            stroke="currentColor"
            strokeWidth="1.2"
          />
        </svg>
      )
    case 'typescript':
      // Crisp geometric TS monogram
      return (
        <svg {...baseProps}>
          <rect
            x="1.5"
            y="2"
            width="13"
            height="12"
            rx="2.2"
            stroke="currentColor"
            strokeWidth="1.2"
          />
          <path
            d="M4 6h4M6 6v5M12.2 7.1c-.3-.7-1-1.1-1.8-1.1-.9 0-1.5.5-1.5 1.2 0 .7.5 1 1.6 1.2 1.1.2 1.7.6 1.7 1.4 0 .8-.7 1.3-1.7 1.3-.9 0-1.6-.4-1.9-1.1"
            stroke="currentColor"
            strokeWidth="1.25"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </svg>
      )
    case 'javascript':
      // Crisp geometric JS monogram
      return (
        <svg {...baseProps}>
          <rect
            x="1.5"
            y="2"
            width="13"
            height="12"
            rx="2.2"
            stroke="currentColor"
            strokeWidth="1.2"
          />
          <path
            d="M6.8 6v3.7c0 .8-.5 1.3-1.3 1.3-.6 0-1.1-.3-1.3-.8M12.2 7.1c-.3-.7-1-1.1-1.8-1.1-.9 0-1.5.5-1.5 1.2 0 .7.5 1 1.6 1.2 1.1.2 1.7.6 1.7 1.4 0 .8-.7 1.3-1.7 1.3-.9 0-1.6-.4-1.9-1.1"
            stroke="currentColor"
            strokeWidth="1.25"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </svg>
      )
    case 'go':
      // Distinct Go speed-lines + GO badge
      return (
        <svg {...baseProps}>
          <path
            d="M1.8 6.2h2.2M1.5 8.2h2M2.2 10.2h1.6"
            stroke="currentColor"
            strokeWidth="1.2"
            strokeLinecap="round"
          />
          <path
            d="M8.8 6.4A2.3 2.3 0 1 0 9 8.6H7.2"
            stroke="currentColor"
            strokeWidth="1.3"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
          <circle
            cx="12.5"
            cy="8"
            r="2.1"
            stroke="currentColor"
            strokeWidth="1.3"
          />
        </svg>
      )
    case 'python':
      // Interlocking Python twin capsules
      return (
        <svg {...baseProps}>
          <path
            d="M8 2.2c-2.2 0-2.6.8-2.6 2v1.3h3.8v.8H4.6c-1.4 0-2.4.9-2.4 2.4s.9 2.3 2.4 2.3h.8V9.5c0-1 .8-1.8 1.9-1.8h2.6c.9 0 1.6-.7 1.6-1.6V4.2c0-1.2-.8-2-3.5-2Z"
            stroke="currentColor"
            strokeWidth="1.2"
            strokeLinejoin="round"
          />
          <path
            d="M8 13.8c2.2 0 2.6-.8 2.6-2v-1.3H6.8v-.8h4.6c1.4 0 2.4-.9 2.4-2.4s-.9-2.3-2.4-2.3h-.8v1.5c0 1-.8 1.8-1.9 1.8H6.1c-.9 0-1.6.7-1.6 1.6v1.9c0 1.2.8 2 3.5 2Z"
            stroke="currentColor"
            strokeWidth="1.2"
            strokeLinejoin="round"
          />
          <circle cx="6.7" cy="4" r="0.65" fill="currentColor" />
          <circle cx="9.3" cy="12" r="0.65" fill="currentColor" />
        </svg>
      )
    case 'rust':
      // Rust cog + inner ring
      return (
        <svg {...baseProps}>
          <circle
            cx="8"
            cy="8"
            r="4.2"
            stroke="currentColor"
            strokeWidth="1.3"
          />
          <circle cx="8" cy="8" r="1.4" fill="currentColor" />
          <path
            d="M8 1.6v1.5M8 12.9v1.5M1.6 8h1.5M12.9 8h1.5M3.5 3.5l1.1 1.1M11.4 11.4l1.1 1.1M12.5 3.5l-1.1 1.1M4.6 11.4l-1.1 1.1"
            stroke="currentColor"
            strokeWidth="1.3"
            strokeLinecap="round"
          />
        </svg>
      )
    case 'markdown':
      // Markdown M↓ emblem
      return (
        <svg {...baseProps}>
          <rect
            x="1.5"
            y="3"
            width="13"
            height="10"
            rx="2"
            stroke="currentColor"
            strokeWidth="1.2"
          />
          <path
            d="M3.7 10.5v-5l2 2.4 2-2.4v5M11.5 5.6v4.6M10 8.8l1.5 1.7 1.5-1.7"
            stroke="currentColor"
            strokeWidth="1.25"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </svg>
      )
    case 'diff':
      // Semantic ± diff glyph (+ in ok, - in bad)
      return (
        <svg {...baseProps}>
          <path
            d="M8 3.2v5.6M5.2 6h5.6"
            className="text-ok"
            stroke="currentColor"
            strokeWidth="1.5"
            strokeLinecap="round"
          />
          <path
            d="M4.8 11.8h6.4"
            className="text-bad"
            stroke="currentColor"
            strokeWidth="1.5"
            strokeLinecap="round"
          />
        </svg>
      )
    case 'shell':
      // Terminal prompt $_ glyph
      return (
        <svg {...baseProps}>
          <rect
            x="1.5"
            y="2.5"
            width="13"
            height="11"
            rx="2"
            stroke="currentColor"
            strokeWidth="1.2"
          />
          <path
            d="M4.2 6.2L6.6 8.2L4.2 10.2M8.2 10.2h3.4"
            stroke="currentColor"
            strokeWidth="1.3"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </svg>
      )
    case 'css':
      // Style hash # glyph
      return (
        <svg {...baseProps}>
          <path
            d="M6.2 2.8L4.8 13.2M11.2 2.8L9.8 13.2M2.8 6h10.8M2.4 10h10.8"
            stroke="currentColor"
            strokeWidth="1.35"
            strokeLinecap="round"
          />
        </svg>
      )
    case 'html':
      // Markup </> glyph
      return (
        <svg {...baseProps}>
          <path
            d="M5 4.8L2 8l3 3.2M11 4.8L14 8l-3 3.2M9.2 3.5L6.8 12.5"
            stroke="currentColor"
            strokeWidth="1.3"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </svg>
      )
    default:
      return renderLucideKind(File, kind, className)
  }
}

export type { FileTypeKind as FileKind }

function renderLucideKind(
  Icon: typeof File,
  kind: FileTypeKind,
  className: string,
) {
  const props = {
    'aria-hidden': true,
    'data-file-kind': kind,
    className,
  } as ComponentProps<typeof File> & { 'data-file-kind': FileTypeKind }
  return createElement(Icon, props)
}

/** A file's kind beside its name: distinct semantic glyph per file family in DTCG tokens. */
export function FileTypeIcon({
  path,
  size = 'sm',
  className,
}: {
  path: string
  size?: keyof typeof SIZE_CLASS
  className?: string
}) {
  const kind = fileTypeKind(path)
  const merged = cn('shrink-0', SIZE_CLASS[size], KIND_TONE[kind], className)
  const lucide = LUCIDE_BY_KIND[kind]
  if (lucide) {
    return renderLucideKind(lucide, kind, merged)
  }
  return <CustomFileGlyph kind={kind} className={merged} />
}
