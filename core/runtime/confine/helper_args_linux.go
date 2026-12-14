// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import "errors"

// ErrNotExplicitPolicy is CheckHelperArgs's answer for arguments that, once their mount layer and
// socket filter are read, are no explicit policy: the session helper's own policy flags, which
// its package reads.
var ErrNotExplicitPolicy = errors.New("confine: the arguments carry no explicit policy")

// CheckHelperArgs reads a helper's arguments (those after HelperArg) as this binary's helper reads
// them, and acts on none: a probe; or a mount layer in either form, the socket filter, and an
// explicit policy. Every field of a payload must be one this binary knows. It is the argument
// contract with the engines that run this binary as their helper: an engine still running while
// an update replaced the binary at its path sends what its own release sent (the published
// releases' forms are the contract test's fixtures). It returns the arguments after the layer
// and the filter with ErrNotExplicitPolicy when what follows them is not an explicit policy.
func CheckHelperArgs(args []string) ([]string, error) {
	if IsMountsProbe(args) || IsProcessViewProbe(args) {
		return nil, nil
	}
	rest, err := CheckMountsLayer(args)
	if err != nil {
		return nil, err
	}
	rest, _ = ConsumeNoUnixSockets(rest)
	if !IsExplicitPolicy(rest) {
		return rest, ErrNotExplicitPolicy
	}
	_, err = decodeExplicit(rest, true)
	return nil, err
}

// CheckMountsLayer is ConsumeMounts without acting: the layer in front of args, in either form, read
// as the helper reads it (a descriptor's number is checked, not read), and the arguments after it.
func CheckMountsLayer(args []string) ([]string, error) {
	switch {
	case len(args) > 0 && args[0] == publishedMountsArg:
		if _, err := decodePublishedMounts(args, true); err != nil {
			return nil, err
		}
		return args[2:], nil
	case len(args) > 0 && args[0] == mountsArg:
		if _, ok := MountsFD(args); !ok {
			return nil, errors.New("mount layer: no valid descriptor")
		}
		return args[2:], nil
	}
	return args, nil
}
