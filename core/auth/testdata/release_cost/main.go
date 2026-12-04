// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Command release_cost is a non-test program that asks for the reduced test
// cost and prints what happened, then the hash it gets. Built with -tags release,
// as every published artifact is, the setter changes nothing; built without the
// tag, it refuses with a panic. Either way the hash keeps the production cost.
package main

import (
	"fmt"
	"os"

	"github.com/olivaresai/olivares/core/auth"
)

func main() {
	func() {
		defer func() {
			if r := recover(); r != nil {
				fmt.Printf("panic: %v\n", r)
			}
		}()
		auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	}()
	h, err := auth.HashPassword("release-cost-probe")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(h)
}
