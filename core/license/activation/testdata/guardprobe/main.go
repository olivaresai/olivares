// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// guardprobe is a program built like any binary (not a test): it prints whether the activation
// client would refuse the production license service, and asks nothing.
package main

import (
	"fmt"

	"github.com/olivaresai/olivares/core/license/activation"
)

func main() {
	fmt.Println(activation.ProductionRefused(activation.DefaultBaseURL))
}
