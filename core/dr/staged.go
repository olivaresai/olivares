// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/olivaresai/olivares/core/secure"
)

// StagedFiles are the files of a restore in the data directory, each beside the one it replaces and under a
// name of its own, until Promote renames them. The data directory belongs to the engine's account, and root may
// run the restore: the directory is held open and each file is one that this process made there, so a link that
// account puts at any of their names leads nowhere.
type StagedFiles struct {
	data   heldDir
	names  []string // what is not promoted yet
	suffix string
}

// StageFiles copies the files called names from the folder from, which no other account can write in, to
// dataDir. The caller closes what it returns.
func StageFiles(from, dataDir string, names []string) (*StagedFiles, error) {
	data, err := openTreeWay(dataDir, "")
	if err != nil {
		return nil, err
	}
	s := &StagedFiles{data: data, suffix: ".tmp-" + rand.Text()}
	for _, name := range names {
		if err := s.stage(from, name); err != nil {
			s.Close()
			return nil, fmt.Errorf("stage %s in %s: %w", name, dataDir, err)
		}
	}
	return s, nil
}

func (s *StagedFiles) at(name string) string { return "." + name + s.suffix }

func (s *StagedFiles) stage(from, name string) error {
	if name != filepath.Base(name) {
		return errors.New("not a plain file name")
	}
	in, err := os.Open(filepath.Join(from, name))
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := s.data.create(s.at(name))
	if err != nil {
		return err
	}
	s.names = append(s.names, name)
	if _, err = io.Copy(out, in); err == nil {
		err = out.Chmod(info.Mode().Perm())
	}
	if err == nil {
		// Before Promote gives it its name: a power cut must not leave that name over no bytes.
		err = secure.SyncFile(out)
	}
	return errors.Join(err, out.Close())
}

// Promote renames the files over the ones they replace, in the order they were given, and returns once
// their names are on the disk.
func (s *StagedFiles) Promote() error {
	for len(s.names) > 0 {
		if err := s.data.rename(s.at(s.names[0]), s.names[0]); err != nil {
			return err
		}
		s.names = s.names[1:]
	}
	return secure.SyncDir(s.data.path)
}

// Close removes the files that were not promoted.
func (s *StagedFiles) Close() {
	for _, name := range s.names {
		_ = s.data.remove(s.at(name))
	}
	s.data.close()
}
