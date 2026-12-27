// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
)

type statusReporterFake struct {
	reads int
	err   error
}

func (*statusReporterFake) APINamespace() string           { return "watcher" }
func (*statusReporterFake) Permissions() []auth.Permission { return nil }
func (*statusReporterFake) APIRoutes(api.RouteRegistrar)   {}
func (*statusReporterFake) StatusEdition() string          { return license.EditionEngineer }
func (f *statusReporterFake) StatusComponents(_ context.Context, tenants []model.TenantID) ([]api.StatusComponent, error) {
	f.reads++
	return []api.StatusComponent{{Name: "watched", Subjects: len(tenants)}}, f.err
}

// What a module watches is on the public status page while the live license covers it and the
// module is on, and however many people read the page the store is read once per
// statusComponentsAge.
func TestStatusComponentsFollowTheLicenseAndTheSwitchAndReadOnce(t *testing.T) {
	edition, on, now := "", true, time.Unix(1_000_000, 0)
	fake := &statusReporterFake{}
	s := newStatusComponents([]api.Module{fake}, &moduleActivity{active: func(string) bool { return on }}, func() string { return edition },
		func(context.Context) ([]model.TenantID, error) {
			return []model.TenantID{model.TenantID(model.NewID())}, nil
		}, discardLogger())
	s.now = func() time.Time { return now }
	count := func(want, reads int, when string) {
		t.Helper()
		if got := s.list(context.Background()); len(got) != want || fake.reads != reads {
			t.Errorf("%s: %d components after %d reads, want %d after %d", when, len(got), fake.reads, want, reads)
		}
	}
	count(0, 0, "with no license")
	edition = license.EditionEngineer
	count(1, 1, "with Olivares AI Engineer")
	count(1, 1, "a second reader")
	now = now.Add(statusComponentsAge)
	count(1, 2, "once the answer is old")
	on = false
	count(0, 2, "with the module off")
	on, edition = true, license.EditionBusiness
	count(1, 2, "with Olivares AI Business")
	edition = ""
	count(0, 2, "when the license ends")

	edition, fake.err, now = license.EditionEngineer, errors.New("unreadable"), now.Add(statusComponentsAge)
	count(0, 3, "when it cannot be read")
	count(0, 3, "a second reader of an unreadable module")
}

// A build with no edition port, as Community, adds nothing.
func TestStatusComponentsNeedAnEditionPort(t *testing.T) {
	fake := &statusReporterFake{}
	s := newStatusComponents([]api.Module{fake}, nil, nil, nil, discardLogger())
	if got := s.list(context.Background()); len(got) != 0 || fake.reads != 0 {
		t.Errorf("components = %v after %d reads, want none", got, fake.reads)
	}
}
