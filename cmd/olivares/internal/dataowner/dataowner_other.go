// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !unix

package dataowner

import (
	"os"
	"path/filepath"
	"strings"
)

// Place is a directory a command writes in; see the unix build.
type Place struct {
	Dir   string
	Names []string
}

// Handover gives nothing away where files carry no numeric owner. The release builds
// are linux and darwin only (.goreleaser.yaml), both unix.
type Handover struct{}

func Begin(string, string, ...Place) (*Handover, error)       { return nil, nil }
func BeginNames(string, string, ...string) (*Handover, error) { return nil, nil }
func Refuse(string, string) error                             { return nil }
func RefuseRead(string, string) error                         { return nil }
func StoreFile(string, string) []Place                        { return nil }
func AccountOf(string) (uid, gid int, ok bool, err error)     { return 0, 0, false, nil }
func (*Handover) Account() (uid, gid int, ok bool)            { return 0, 0, false }
func (*Handover) Keep(...string)                              {}
func (*Handover) Finish(_ func(string), result error) error   { return result }
func MatchDirOwner(*os.File, string) error                    { return nil }

// Owner gives nothing away where files carry no numeric owner.
type Owner struct{}

func For(string, string) (*Owner, error) { return nil, nil }
func (*Owner) Give(*os.File) error       { return nil }

// Inside reports whether path lies below dir, both made absolute first.
func Inside(path, dir string) bool {
	rel, err := filepath.Rel(abs(dir), abs(path))
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func abs(p string) string {
	if a, err := filepath.Abs(p); err == nil {
		return a
	}
	return filepath.Clean(p)
}
