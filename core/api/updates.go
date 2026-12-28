// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/auth"
)

// UpdateService is the console's Updates page: the installed version, the newest
// signed release in this instance's channel with its notes, and the one action that
// installs it. The composition root implements it by running `olivares upgrade`, so
// the console and the CLI verify, install and refuse in exactly the same way; this
// package owns only the route and its authorization.
type UpdateService interface {
	// UpdateStatus checks the channel now and reports what it found. A channel that
	// cannot be reached is a CheckError in the reply, not a failure of the call: the
	// page still names the installed version.
	UpdateStatus(ctx context.Context) (UpdateStatusDTO, error)
	// UpdateBaseline is what the engine knows WITHOUT asking the channel: its edition,
	// version, running sessions and any licensed-edition step. It makes no network call.
	UpdateBaseline(ctx context.Context) UpdateStatusDTO
	// ApplyUpdate installs the newest release (verified and atomic, as `olivares
	// upgrade --yes`) and restarts the engine on it. actor is the administrator who asked.
	ApplyUpdate(ctx context.Context, actor auth.Principal) (UpdateStatusDTO, error)
}

// The answers of AutomaticUpdates. AutomaticUpdatesYes means that every condition was read and holds.
const (
	AutomaticUpdatesYes     = "yes"
	AutomaticUpdatesNo      = "no"
	AutomaticUpdatesUnknown = "unknown"
)

// AutomaticUpdates is whether this server takes Olivares AI releases by itself: the same answer in
// `olivares doctor` and in the health summary. No is a choice, not a fault.
type AutomaticUpdates struct {
	Answer string `json:"answer"`
	// Reason says what decided the answer: what installs the releases, what leaves them out, or what
	// could not be read.
	Reason string `json:"reason"`
	// Tool and NextRun come with yes: what installs the releases, and when it runs next (RFC 3339, UTC),
	// where the host says it. The service restarts when it installs one.
	Tool    string `json:"tool,omitempty"`
	NextRun string `json:"next_run,omitempty"`
	// Command is what an administrator runs to change a no or an unknown on this system. The server never runs it.
	Command string `json:"command,omitempty"`
}

// UpdateStatusDTO is the Updates page.
type UpdateStatusDTO struct {
	// Edition is the build edition: community or enterprise.
	Edition string `json:"edition"`
	// Version is the version this engine runs now. After an apply it is still the old
	// one until the engine has restarted.
	Version string `json:"version"`
	Channel string `json:"channel"`
	// Available is the newest release in the channel, when the check reached it.
	Available       string `json:"available,omitempty"`
	UpdateAvailable bool   `json:"update_available"`
	// ManifestVerified reports a successful signature check of the available release
	// manifest, not an attestation of the installed binary or downloaded artifact.
	// Omitted when the existing upgrade command did not report verification.
	ManifestVerified bool   `json:"manifest_verified,omitempty"`
	ReleasedAt       string `json:"released_at,omitempty"`
	Notes            string `json:"notes,omitempty"`
	// Security marks a release that fixes a published advisory.
	Security   bool     `json:"security,omitempty"`
	Advisories []string `json:"advisories,omitempty"`
	// CheckError says why the channel could not be checked or the update could not
	// be planned, in the words `olivares upgrade` uses.
	CheckError string `json:"check_error,omitempty"`
	// RunningSessions is how many sessions this engine runs now. The restart that
	// applies an update stops every one of them (each can be resumed).
	RunningSessions int `json:"running_sessions"`
	// RestartRequired says a newer binary than the one running is already installed
	// (an apply whose restart did not happen); the engine runs the old version until
	// its service manager restarts it.
	RestartRequired bool `json:"restart_required,omitempty"`
	// Restarting says the engine is restarting itself on the new version; the
	// console waits for it and reconnects.
	Restarting bool `json:"restarting,omitempty"`
	// EditionSwitch is present on a Community build that holds a live Business or Enterprise
	// license: the move to the licensed build, which the plan above then describes.
	EditionSwitch *EditionSwitchDTO `json:"edition_switch,omitempty"`
	// CheckedAt is when the channel facts above were checked; absent when this engine
	// has not checked since it started (a plain read asks the network nothing).
	CheckedAt string `json:"checked_at,omitempty"`
	// Warnings is what the pre-upgrade check of that check found, in `olivares upgrade`'s
	// own words and order: a registered folder the update will refuse at every use, a
	// license CRL it could not record. Empty after a check that found nothing; absent
	// before any check.
	Warnings []string `json:"warnings,omitempty"`
}

// lastUpdateCheck keeps the Updates page's last channel check in this process.
type lastUpdateCheck struct {
	mu  sync.Mutex
	dto *UpdateStatusDTO
}

// EditionSwitchDTO is the one next step from a Community build to the licensed build, for the
// way this installation was installed.
type EditionSwitchDTO struct {
	// To is the edition the license entitles: engineer, business or enterprise (one licensed build).
	To string `json:"to"`
	// Install is how this engine was installed: binary, container, package, appliance, wsl,
	// kubernetes, or unknown when the package manager could not be asked who owns the binary.
	Install string `json:"install"`
	// Command is the exact command for this installation; empty where the manifest does it.
	Command string `json:"command,omitempty"`
	// Then says what follows the command.
	Then string `json:"then"`
	// ConsoleAction says the console's apply takes the step itself, so it shows a button.
	ConsoleAction bool `json:"console_action"`
	// Route is "activate" on a server activated with a key: Command is then `olivares activate`, which finishes the
	// switch from the activation the server stores, with no key, connection or download token. Absent otherwise.
	Route string `json:"route,omitempty"`
}

var (
	// ErrUpdatesUnavailable: no update service is wired. 501.
	ErrUpdatesUnavailable = errors.New("api: updates are not available on this engine")
	// ErrUpdateRefused: `olivares upgrade` refused or failed; nothing was installed
	// (or the previous binary was restored). The wrapped text is its own reason. 409.
	ErrUpdateRefused = errors.New("update refused")
	// ErrUpdateRestartUnavailable: the new version is installed, but the engine could
	// not restart itself on it. 503.
	ErrUpdateRestartUnavailable = errors.New("api: the engine cannot restart itself on the new version")
)

func (s *Server) updateSvc(w http.ResponseWriter, r *http.Request) (UpdateService, bool) {
	if s.updates == nil {
		s.writeError(w, r, ErrUpdatesUnavailable)
		return nil, false
	}
	return s.updates, true
}

// handleUpdateStatus answers the Updates page. A plain read asks the release channel
// nothing: it answers what the engine knows and the last check this process made.
// ?check=true checks the channel now, keeps the answer and returns it.
func (s *Server) handleUpdateStatus(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	svc, ok := s.updateSvc(w, r)
	if !ok {
		return
	}
	if r.URL.Query().Get("check") == "true" {
		dto, err := svc.UpdateStatus(r.Context())
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		dto.CheckedAt = time.Now().UTC().Format(time.RFC3339)
		s.lastUpdateCheck.mu.Lock()
		kept := dto
		s.lastUpdateCheck.dto = &kept
		s.lastUpdateCheck.mu.Unlock()
		writeJSON(w, http.StatusOK, dto)
		return
	}
	out := svc.UpdateBaseline(r.Context())
	s.lastUpdateCheck.mu.Lock()
	last := s.lastUpdateCheck.dto
	s.lastUpdateCheck.mu.Unlock()
	if last != nil {
		// The channel's facts come from the last check; what changes without the
		// network (the running version, the sessions) is read now.
		out.Channel, out.Available, out.UpdateAvailable = last.Channel, last.Available, last.UpdateAvailable
		out.ManifestVerified, out.ReleasedAt, out.Notes = last.ManifestVerified, last.ReleasedAt, last.Notes
		out.Security, out.Advisories, out.CheckError = last.Security, last.Advisories, last.CheckError
		out.RestartRequired, out.CheckedAt, out.Warnings = last.RestartRequired, last.CheckedAt, last.Warnings
	}
	writeJSON(w, http.StatusOK, out)
}

// handleApplyUpdate replaces the engine binary, so it needs the administrative
// step-up like the other privilege-shaped writes (license, modules, activation).
func (s *Server) handleApplyUpdate(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	if !s.requireStepUp(w, r, p) {
		return
	}
	svc, ok := s.updateSvc(w, r)
	if !ok {
		return
	}
	// The reply waits for the install with no total of its own: stallDeadlines bounds only a
	// client that stops reading, and `olivares upgrade` ends a stalled transfer (--timeout).
	dto, err := svc.ApplyUpdate(r.Context(), p)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}
