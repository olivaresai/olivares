//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import "net/http"

// editionGraphReady asks nothing in Community: the build holds only the access map's
// namespace, so no graph materializes. It holds only the inventory's namespace too, so
// the bus drain and the seeded live sessions are the signal that the batch has drained
// (waitForGraph).
func (h *harness) editionGraphReady(string) error { return nil }

// editionDemoGraphStatus is what the demo's access graph read answers in a Community test
// binary, which runs without the route gate (beforeTests): the namespace holds no route.
func editionDemoGraphStatus() int { return http.StatusNotFound }
