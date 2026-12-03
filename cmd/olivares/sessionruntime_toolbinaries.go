// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/toolinstall"
	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/modules/sessions"
)

// toolBinaryDetectBudget bounds one detection or probe for a profile's binary path.
const toolBinaryDetectBudget = 45 * time.Second

// toolBinaries gives the sessions module the installer's view of a tool's executables
// (sessions.WithToolBinaries): which ones a profile may choose, and the version probe of
// one of them before each launch.
type toolBinaries struct {
	detect           func(context.Context, toolinstall.DetectOptions) ([]toolinstall.Candidate, error)
	root, home, path string
}

// acceptedToolCandidate is what the engine itself treats as the tool: an executable whose
// release is verified (registered, manifest-corroborated) or merely observed, never an
// unverified release (its receipt no longer re-verifies) or a damaged one. For a tool
// whose program name is too generic to be evidence of it (NoPATHFallback, Cursor's
// `agent`), only the managed install counts, as for the node's own resolution.
func acceptedToolCandidate(driver string, c toolinstall.Candidate) bool {
	if !c.Executable {
		return false
	}
	switch c.Match {
	case toolinstall.MatchRegistered, toolinstall.MatchManifestCorroborated, toolinstall.MatchUnregisteredObserved:
	default:
		return false
	}
	if facts, ok := driverfacts.Lookup(driver); ok && facts.NoPATHFallback && c.Origin != "managed" {
		return false
	}
	return true
}

func (b toolBinaries) run(ctx context.Context, driver, probe string) ([]toolinstall.Candidate, error) {
	opts := toolinstall.DetectOptions{Driver: driver, Root: b.root, PathEnv: b.path, Home: b.home, NoAuthObservation: true}
	if probe != "" {
		opts.ProbePaths = []string{probe}
	} else {
		// Listing reads no digest and runs nothing.
		opts.NoDigest = true
	}
	ctx, cancel := context.WithTimeout(ctx, toolBinaryDetectBudget)
	defer cancel()
	return b.detect(ctx, opts)
}

// list is the executables a profile may choose for the tool.
func (b toolBinaries) list(ctx context.Context, driver string) ([]string, error) {
	found, err := b.run(ctx, driver, "")
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, c := range found {
		if acceptedToolCandidate(driver, c) {
			paths = append(paths, c.Path)
		}
	}
	return paths, nil
}

// probe runs the bounded version probe of one chosen path and answers the exact file it
// ran (symlinks resolved) with that file's identity. The file must be the same before and
// after the probe: one replaced while it was probed is refused.
func (b toolBinaries) probe(ctx context.Context, driver, path string) (sessions.ProbedProgram, error) {
	before, err := os.Stat(path)
	if err != nil {
		return sessions.ProbedProgram{}, err
	}
	found, err := b.run(ctx, driver, path)
	if err != nil {
		return sessions.ProbedProgram{}, err
	}
	for _, c := range found {
		if c.Path != path && c.Resolved != path {
			continue
		}
		if !acceptedToolCandidate(driver, c) {
			return sessions.ProbedProgram{}, errors.New("the executable is not one this engine treats as the tool")
		}
		if c.Probe == nil || c.ProbeError != "" || strings.TrimSpace(c.Probe.Output) == "" {
			return sessions.ProbedProgram{}, errors.New("the executable did not answer its version probe")
		}
		resolved := c.Resolved
		if resolved == "" {
			resolved = c.Path
		}
		after, err := os.Stat(resolved)
		if err != nil {
			return sessions.ProbedProgram{}, err
		}
		if !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
			return sessions.ProbedProgram{}, errors.New("the executable changed while it was probed")
		}
		return sessions.ProbedProgram{Path: resolved, Info: after, Version: strings.TrimSpace(c.Probe.Output)}, nil
	}
	return sessions.ProbedProgram{}, errors.New("the executable was not found by this engine's detection")
}
