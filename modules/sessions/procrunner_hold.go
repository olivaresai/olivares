// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"fmt"
	"slices"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// holdMountsUnavailable is replaced only in tests to simulate a host without unprivileged user
// and mount namespaces.
var holdMountsUnavailable = confine.MountsUnavailable

// readOnlyInPolicy reports whether policy grants dir read-only or sealed without granting it
// read-write (or any overlapping read-write grant).
func readOnlyInPolicy(policy *confine.Policy, dir string) bool {
	if policy == nil || dir == "" {
		return false
	}
	if slices.ContainsFunc(policy.ReadWrite, func(p string) bool { return pathsOverlap(p, dir) }) {
		return false
	}
	return slices.ContainsFunc(policy.Sealed, func(p string) bool { return pathsOverlap(p, dir) }) ||
		slices.ContainsFunc(policy.ReadOnly, func(p string) bool { return pathsOverlap(p, dir) })
}

// tightenChildPolicy ensures next never weakens prev or held: any path that prev held read-only
// or sealed (and not read-write), and any path overlapping held, is removed from next.ReadWrite
// and placed in both next.ReadOnly and next.Sealed.
func tightenChildPolicy(prev, next *confine.Policy, held []string) {
	if next == nil {
		return
	}
	var locked []string
	if prev != nil {
		for _, p := range slices.Concat(prev.ReadOnly, prev.Sealed) {
			if p != "" && !slices.ContainsFunc(prev.ReadWrite, func(rw string) bool { return pathsOverlap(rw, p) }) {
				locked = appendUniquePath(locked, p)
			}
		}
	}
	for _, h := range held {
		if h != "" {
			locked = appendUniquePath(locked, h)
		}
	}
	if len(locked) == 0 {
		return
	}
	matchesLocked := func(path string) bool {
		return slices.ContainsFunc(locked, func(l string) bool { return pathsOverlap(path, l) })
	}
	var writable []string
	for _, path := range next.ReadWrite {
		if matchesLocked(path) {
			next.ReadOnly = appendUniquePath(next.ReadOnly, path)
			next.Sealed = appendUniquePath(next.Sealed, path)
			continue
		}
		writable = append(writable, path)
	}
	next.ReadWrite = writable
	for _, path := range next.ReadOnly {
		if matchesLocked(path) {
			next.Sealed = appendUniquePath(next.Sealed, path)
		}
	}
}

// LocalChildPolicy builds the confinement policy for a managed local child (such as a local
// stdio MCP server) started on behalf of a session, in one place: it preserves any read-only or
// sealed restriction already on spec.Confinement and every legal hold in spec.HeldFolders so no
// caller can ever replace ReadOnly or Sealed with ReadWrite. It returns the policy (nil when
// session confinement is not configured) and whether spec.Dir is read-only.
func (m *Module) LocalChildPolicy(spec *LaunchSpec) (*confine.Policy, bool) {
	prev := spec.Confinement
	readOnlyDir := readOnlyInPolicy(prev, spec.Dir) ||
		slices.ContainsFunc(spec.HeldFolders, func(h string) bool { return spec.Dir != "" && pathsOverlap(spec.Dir, h) })
	var rw []string
	if !readOnlyDir && spec.Dir != "" {
		rw = []string{spec.Dir}
	}
	policy := m.ConfinementPolicy(rw, nil)
	if policy == nil {
		return nil, readOnlyDir
	}
	if readOnlyDir && spec.Dir != "" {
		policy.ReadOnly = appendUniquePath(policy.ReadOnly, spec.Dir)
		policy.Sealed = appendUniquePath(policy.Sealed, spec.Dir)
		spec.ConfinementRequired = true
		spec.ConfinementRequireTruncateProtection = true
	}
	tightenChildPolicy(prev, policy, spec.HeldFolders)
	spec.Confinement = policy
	return policy, readOnlyDir
}

// holdConfinement keeps every folder a legal hold covers (spec.HeldFolders) read-only to the
// child whatever its policy grants. It is applied where every native child's policy becomes its
// command (procRunner.command), so no launch, and nothing that completes one (a managed local MCP
// server's ResolveInFolder), can give a held folder back to the child writable:
//
//   - a writable grant (ReadWrite or a no-delete folder) that is a held folder, lies inside one or
//     contains one becomes read-only and sealed;
//   - every grant that overlaps a held folder is sealed, so truncation is stopped;
//   - the held part of each grant is bound read-only in the child's mount namespace at every
//     Landlock ABI (holdMounts), so modes, times and extended attributes, which Landlock does not
//     govern, stay as they are too.
//
// A host that cannot do all of that (no Landlock, no user and mount namespace) starts no such
// child: the refusal is a confine.HostLimitError that names what the host lacks. Only read-only
// SFTP (spec.allowHeldWithoutMounts, sftp-server -R) keeps working without mount namespaces so
// reading through SFTP remains available on hosts that lack them.
func holdConfinement(spec *LaunchSpec, policy *confine.Policy) error {
	if len(spec.HeldFolders) == 0 {
		return nil
	}
	spec.ConfinementRequired = true
	if state := confine.Probe(); state.Mode != confine.ModeLandlock {
		return &confine.HostLimitError{Msg: "this host cannot confine programs (" + state.Reason + "); the program was not started"}
	}
	mountsErr := holdMountsUnavailable()
	if mountsErr != nil && !spec.allowHeldWithoutMounts {
		return &confine.HostLimitError{Msg: fmt.Sprintf("this host gives a program no user and mount namespace to bind the folder read-only (%v); olivares doctor names the step; the program was not started", mountsErr)}
	}
	if mountsErr == nil {
		spec.ConfinementRequireTruncateProtection = true
	}
	policy.ReadWrite, policy.ReadOnly, policy.Sealed = slices.Clone(policy.ReadWrite), slices.Clone(policy.ReadOnly), slices.Clone(policy.Sealed)
	held := func(path string) bool {
		return slices.ContainsFunc(spec.HeldFolders, func(h string) bool { return pathsOverlap(path, h) })
	}
	tightenChildPolicy(nil, policy, spec.HeldFolders)
	var noDelete []string
	for _, path := range spec.ConfinementNoDelete {
		if held(path) {
			policy.ReadOnly = appendUniquePath(policy.ReadOnly, path)
			policy.Sealed = appendUniquePath(policy.Sealed, path)
			continue
		}
		noDelete = append(noDelete, path)
	}
	spec.ConfinementNoDelete = noDelete
	// Nothing is made in a held folder for the child either (a missing Git guard file): the node
	// is not made, nor bound on its own, as the whole folder is bound read-only.
	var made []string
	spec.ConfinementMounts.Create = slices.DeleteFunc(slices.Clone(spec.ConfinementMounts.Create), func(n confine.Node) bool {
		if held(n.Path) {
			made = append(made, n.Path)
			return true
		}
		return false
	})
	spec.ConfinementMounts.ReadOnly = slices.DeleteFunc(slices.Clone(spec.ConfinementMounts.ReadOnly), func(path string) bool { return slices.Contains(made, path) })
	return nil
}

// holdMounts are the read-only binds that keep the held part of each of policy's grants
// unchanged in the child's mount namespace: the grant itself when it lies in a held folder, the
// held folder when it lies in the grant. A held folder the child is granted nothing of is not
// bound: the child cannot reach it.
func holdMounts(held []string, policy confine.Policy, dir string) []string {
	grants := slices.Concat(policy.ReadWrite, policy.ReadOnly, policy.Sealed)
	if dir != "" {
		grants = append(grants, dir)
	}
	var binds []string
	// Every path explicitly listed in spec.HeldFolders (primary folder, held read_only_folders
	// passed via ConfinementFiles, or held MCP directory arguments) must be bound read-only.
	for _, folder := range held {
		if h := resolvedPath(folder); h != "" {
			binds = appendUniquePath(binds, h)
		}
	}
	for _, grant := range grants {
		for _, folder := range held {
			switch g, h := resolvedPath(grant), resolvedPath(folder); {
			case !pathsOverlap(g, h):
			case pathWithin(g, h):
				binds = appendUniquePath(binds, g)
			default:
				binds = appendUniquePath(binds, h)
			}
		}
	}
	return binds
}

func appendUniquePath(list []string, path string) []string {
	if slices.Contains(list, path) {
		return list
	}
	return append(list, path)
}
