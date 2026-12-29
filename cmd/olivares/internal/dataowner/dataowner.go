// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package dataowner gives what a command run by root writes into the engine's data
// directory to the account that owns that directory, and refuses a run by any other
// account that could not do so, before anything is written.
//
// A package install runs the engine as its own account (User=olivares, Group=olivares).
// The data directory belongs to that account, as the package, the unit's
// StateDirectory= and the container image make it, and so does every file the engine
// writes there. An operator runs some commands against that directory as root
// (`olivares dr restore`, `olivares license install`, `olivares license trust set`, ...):
// each file such a run creates is root's, mode 0600, and the engine, which cannot open
// it, refuses to start or keeps running without it.
//
// Every such command takes the same three steps through this package:
//
//	h, err := dataowner.Begin(dataDir, "olivares license install …")  // before any write
//	...write...
//	err = h.Finish(note, err)                                          // on every path out
//
// The account is read from the data directory, never assumed. Only what this run
// created is given to it: an entry root owned before the run began keeps its owner, and
// so does a package's install-manifest.json (root:olivares 0640 on purpose), also one that
// a package installed during the run has just placed. An entry another account owns is
// never touched. Modes are left as written: each writer
// already gives a file the mode the engine gives it.
//
// The walk and every change go through os.Root, so a name planted in the directory
// while the command runs (a symbolic link to /etc, say) cannot lead root's chown out
// of it, and Lchown changes a link itself, never what it points at. A regular file
// with more than one name is never given away: a file the command wrote has one, and
// a second name is how the directory's account would point root's chown at a root
// file elsewhere on the same filesystem.
package dataowner
