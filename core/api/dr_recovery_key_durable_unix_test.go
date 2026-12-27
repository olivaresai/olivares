// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package api

import (
	"testing"

	"github.com/olivaresai/olivares/core/secure/securetest"
)

// Every backup the install takes unattended is sealed with its recovery key from the first
// start: the key is on the disk before the first backup can be sealed with it.
func TestRecoveryKeySurvivesAPowerCut(t *testing.T) {
	data := t.TempDir()
	s := &Server{drSvc: newDRService(DRConfig{DataDir: data})}
	disk := securetest.Watch(t)
	if err := s.prepareRecoveryKey(true); err != nil {
		t.Fatal(err)
	}
	disk.MustSurvive(t, s.drSvc.cfg.PassphraseFile)
}
