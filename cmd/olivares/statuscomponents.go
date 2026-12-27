// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
)

// statusReporter is a module that adds components to the public status page.
type statusReporter interface {
	APINamespace() string
	// StatusEdition is the smallest edition whose status page carries them.
	StatusEdition() string
	StatusComponents(ctx context.Context, tenants []model.TenantID) ([]api.StatusComponent, error)
}

const (
	// statusComponentsAge is how long an answer is given again. GET /status needs no sign-in,
	// so its readers must not decide how often the store is read.
	statusComponentsAge     = 15 * time.Second
	statusComponentsTimeout = 2 * time.Second
)

// statusComponents answers what the modules the live edition serves add to GET /status.
type statusComponents struct {
	reporters []statusReporter
	activity  *moduleActivity
	edition   func() string
	tenants   func(context.Context) ([]model.TenantID, error)
	log       *slog.Logger
	now       func() time.Time

	mu   sync.Mutex
	read map[string]statusRead
}

type statusRead struct {
	at         time.Time
	components []api.StatusComponent
}

func newStatusComponents(mods []api.Module, activity *moduleActivity, edition func() string, tenants func(context.Context) ([]model.TenantID, error), log *slog.Logger) *statusComponents {
	s := &statusComponents{activity: activity, edition: edition, tenants: tenants, log: log, now: time.Now, read: map[string]statusRead{}}
	for _, m := range mods {
		if r, ok := m.(statusReporter); ok {
			s.reporters = append(s.reporters, r)
		}
	}
	return s
}

// list asks the license and the module's switch on every read, and the store once per
// statusComponentsAge. A module that cannot be read adds nothing, and the log says so.
func (s *statusComponents) list(ctx context.Context) []api.StatusComponent {
	if s.edition == nil {
		return nil
	}
	var out []api.StatusComponent
	for _, r := range s.reporters {
		if license.EditionCovers(s.edition(), r.StatusEdition()) && s.activity.runs(r.APINamespace()) {
			out = append(out, s.of(ctx, r)...)
		}
	}
	return out
}

func (s *statusComponents) of(ctx context.Context, r statusReporter) []api.StatusComponent {
	s.mu.Lock()
	defer s.mu.Unlock()
	name := r.APINamespace()
	if last, ok := s.read[name]; ok && s.now().Sub(last.at) < statusComponentsAge {
		return last.components
	}
	// The answer is every reader's: one that leaves does not cut it short.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), statusComponentsTimeout)
	defer cancel()
	tenants, err := s.tenants(ctx)
	var components []api.StatusComponent
	if err == nil {
		components, err = r.StatusComponents(ctx, tenants)
	}
	if err != nil {
		s.log.Warn("the status page leaves out what a module watches: it could not be read", "module", name, "err", err)
		components = nil
	}
	s.read[name] = statusRead{at: s.now(), components: components}
	return components
}
