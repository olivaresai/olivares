// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A callback ref that focuses an element when it mounts: `<input ref={focusOnMount} />`.
//
// `autoFocus` is for a dialog (WCAG 2.4.3; the lint rule jsx-a11y/no-autofocus holds that line). An
// inline editor, a search bar or a rename field opens on a person's own action and replaces the
// control they used, so focus would fall to the page if nothing took it. The function is one stable
// reference, so React calls it once, at mount: a later render does not take focus back. To do it
// only when a condition holds, pass it conditionally: `ref={ready ? focusOnMount : undefined}`.
export function focusOnMount(element: HTMLElement | null): void {
  element?.focus()
}
