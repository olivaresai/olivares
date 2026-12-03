// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE FIGURES A FOLDER ADDS TO THE ADMIN OVERVIEW (area A2, row 2.4). A folder that is not in
// every console (Health, Security) offers its figure in `<folder>/overview-figure.tsx`, found
// here the way the registry finds `edition-views.tsx`: a console built without the folder has
// no figure and no code that names it. The Overview draws a figure only for a role that may
// read what it reads and only where the module runs, so a figure never makes a refused read.
import type { ComponentType } from 'react'

export interface OverviewFigure {
  id: string
  /** Its place in the strip: License 10, Health 20, People 30, Sessions 40, Spend 50, Findings 60. */
  order: number
  /** The read it makes: the figure is drawn, and the read made, only for a role that holds it. */
  permission: string
  /** One cell of the strip (MetricStat), with its own loading, empty and error states. */
  Figure: ComponentType
}

export const OVERVIEW_FIGURES: readonly OverviewFigure[] = Object.values(
  import.meta.glob<readonly OverviewFigure[]>('../*/overview-figure.tsx', {
    eager: true,
    import: 'OVERVIEW_FIGURES',
  }),
).flat()
