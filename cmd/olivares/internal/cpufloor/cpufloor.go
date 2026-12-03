// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package cpufloor tells what this processor lacks of the x86-64 level a program needs. The
// container image's userland (AlmaLinux's x86_64_v2 build) needs x86-64-v2, and on a processor
// without it the first program the image starts would stop in glibc's own check; the engine is
// built for the x86-64 baseline, so it can look first and say why.
package cpufloor

import (
	"fmt"
	"runtime"

	"golang.org/x/sys/cpu"
)

// Features are the x86-64-v2 features this package reads, as the processor reports them.
type Features struct {
	SSE3, SSSE3, SSE41, SSE42, POPCNT, CX16 bool
}

// This is the processor the program runs on.
func This() Features {
	x := cpu.X86
	return Features{SSE3: x.HasSSE3, SSSE3: x.HasSSSE3, SSE41: x.HasSSE41, SSE42: x.HasSSE42, POPCNT: x.HasPOPCNT, CX16: x.HasCX16}
}

// Missing returns the features of level that f lacks, in the level's order. Only x86-64-v2 is
// known: SSE3, SSSE3, SSE4.1, SSE4.2, POPCNT and CMPXCHG16B (its last feature, LAHF-SAHF in 64-bit
// mode, came on every processor that has those). On another architecture than amd64 an x86-64
// level names nothing this processor could lack.
func Missing(level string, arch string, f Features) ([]string, error) {
	if level != "x86-64-v2" {
		return nil, fmt.Errorf("unknown CPU level %q (known: x86-64-v2)", level)
	}
	if arch != "amd64" {
		return nil, nil
	}
	var missing []string
	for _, feature := range []struct {
		name string
		has  bool
	}{{"SSE3", f.SSE3}, {"SSSE3", f.SSSE3}, {"SSE4.1", f.SSE41}, {"SSE4.2", f.SSE42}, {"POPCNT", f.POPCNT}, {"CMPXCHG16B", f.CX16}} {
		if !feature.has {
			missing = append(missing, feature.name)
		}
	}
	return missing, nil
}

// Check is Missing for this processor and architecture.
func Check(level string) ([]string, error) { return Missing(level, runtime.GOARCH, This()) }
