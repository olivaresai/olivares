// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
)

// HostAdminState is where a seedless appliance's host-administrator path stands.
type HostAdminState string

const (
	// HostAdminOpen: no account is in the host's wheel group and the path was never used.
	HostAdminOpen HostAdminState = "open"
	// HostAdminExists: an account is in wheel (a seed, Anaconda's User Creation spoke, or an
	// administrator who made one): the host already has an administrator.
	HostAdminExists HostAdminState = "admin_exists"
	// HostAdminClosed: the path created its account once and is closed for good.
	HostAdminClosed HostAdminState = "closed"
	// HostAdminUnavailable: this install has no host-administrator helper (anything but a
	// seedless appliance image).
	HostAdminUnavailable HostAdminState = "unavailable"
)

// HostAdminRequest is what the engine hands the appliance's one-shot root helper: the account
// name, the SHA-512 crypt hash of the password (never the password), and the setup token the
// person presented, which the helper checks again against its own root-only copy.
type HostAdminRequest struct {
	Account      string `json:"account"`
	PasswordHash string `json:"password_hash"`
	SetupToken   string `json:"setup_token"`
}

// HostAdmin is the appliance's host-administrator path. The composition root sets it on a seedless
// appliance image only.
type HostAdmin interface {
	// State measures the path from the host: the wheel group and the helper's closing marker.
	State(context.Context) (HostAdminState, error)
	// Create hands req to the helper and returns nil once the helper has closed the path and the
	// account is measured in wheel. ErrHostAdminClosed, ErrHostAdminExists and ErrHostAdminBusy
	// are its refusals; any other error means the account was not measured.
	Create(context.Context, HostAdminRequest) error
}

var (
	// ErrHostAdminClosed: the path was already used.
	ErrHostAdminClosed = errors.New("the host administrator was already created; this path is closed")
	// ErrHostAdminExists: the host already has an account in wheel.
	ErrHostAdminExists = errors.New("the host already has an administrator account")
	// ErrHostAdminBusy: a request is already in the helper's hands.
	ErrHostAdminBusy = errors.New("a host administrator request is already in progress")
)

type hostAdminInput struct {
	Token    string `json:"token"`
	Account  string `json:"account"`
	Password string `json:"password"`
}

// hostAdminOpen reports whether setup must leave its token for the host-administrator step: the
// helper is there and the path is open. Any failure to measure answers false, which keeps setup's
// own single-use behavior.
func (s *Server) hostAdminOpen(ctx context.Context) bool {
	if s.hostAdmin == nil {
		return false
	}
	state, err := s.hostAdmin.State(ctx)
	return err == nil && state == HostAdminOpen
}

// handleHostAdminState answers GET /v1/setup/host-admin: whether the console's first run offers
// the host-administrator step.
func (s *Server) handleHostAdminState(w http.ResponseWriter, r *http.Request, _ ModuleContext) {
	state := HostAdminUnavailable
	if s.hostAdmin != nil {
		var err error
		if state, err = s.hostAdmin.State(r.Context()); err != nil {
			s.writeError(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"state": string(state)})
}

// handleHostAdminCreate answers POST /v1/setup/host-admin: on a seedless appliance image, the
// product administrator who has just been created makes their own host account, in wheel, for
// Cockpit (9090) and SSH. It needs the product administrator's session (system:admin) AND
// the one-time setup token, which setup left unused for this step (handleSetup): the token is shown
// only on the machine's own console, so presenting it proves console access, which already means
// root on the box. It is deny-closed in this order: 501 without a helper, 410 once the path was
// used, 409 while any account is in wheel, 403 without the token, 400 on a refused name or password.
// The password is hashed here; the helper receives the hash. On success the token is consumed and
// one audit record names who, when and the account, never the hash.
func (s *Server) handleHostAdminCreate(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if s.hostAdmin == nil {
		writeJSON(w, http.StatusNotImplemented, ErrorBody("host_admin_unavailable",
			"this install has no host administrator path; it exists on a seedless appliance image only"))
		return
	}
	// One request at a time: the helper takes one, and the state below must not change between
	// the check and the hand-over by another request of this engine.
	s.hostAdminMu.Lock()
	defer s.hostAdminMu.Unlock()

	var in hostAdminInput
	if err := decodeJSON(w, r, &in); err != nil {
		s.badRequest(w, r, RequestBodyErrorMessage(err, "invalid JSON body"))
		return
	}
	state, err := s.hostAdmin.State(r.Context())
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	switch state {
	case HostAdminOpen:
	case HostAdminClosed:
		s.writeHostAdminRefusal(w, ErrHostAdminClosed)
		return
	case HostAdminExists:
		s.writeHostAdminRefusal(w, ErrHostAdminExists)
		return
	default:
		writeJSON(w, http.StatusNotImplemented, ErrorBody("host_admin_unavailable",
			"this install has no host administrator path; it exists on a seedless appliance image only"))
		return
	}
	if s.setupTok == nil {
		s.writeError(w, r, errForbidden)
		return
	}
	ok, err := s.setupTok.Match(in.Token)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if !ok {
		s.writeError(w, r, errForbidden)
		return
	}
	if err := secure.ValidHostAccountName(in.Account); err != nil {
		writeJSON(w, http.StatusBadRequest, ErrorBody("host_account_name_invalid",
			"the account name must be 1 to 32 characters of a-z, 0-9, _ and -, start with a letter or _, and not be a system account's name"))
		return
	}
	if err := secure.ValidHostPassword(in.Password, in.Account); err != nil {
		writeJSON(w, http.StatusBadRequest, ErrorBody("host_password_weak",
			"the password must be 12 to 256 characters of printable text and differ from the account name"))
		return
	}
	hash, err := secure.HashHostPassword(in.Password)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	// Once handed over, the helper runs to its end whatever the browser does: the engine still
	// measures the outcome, consumes the token and writes the record.
	ctx := context.WithoutCancel(r.Context())
	if err := s.hostAdmin.Create(ctx, HostAdminRequest{Account: in.Account, PasswordHash: hash, SetupToken: in.Token}); err != nil {
		if errors.Is(err, ErrHostAdminClosed) || errors.Is(err, ErrHostAdminExists) || errors.Is(err, ErrHostAdminBusy) {
			s.writeHostAdminRefusal(w, err)
			return
		}
		s.log.Error("api: the host administrator was not created", "err", err)
		writeJSON(w, http.StatusBadGateway, ErrorBody("host_admin_failed",
			"the host administrator was not created; the reason is in `journalctl -u olivares-host-admin` on the machine's console"))
		return
	}
	// The token has done its last job: setup is complete and the host has its administrator.
	if err := s.setupTok.Consume(); err != nil {
		s.log.Error("api: failed to consume setup token after the host administrator", "err", err)
	}
	if err := s.auditHostAdmin(ctx, mc, in.Account); err != nil {
		// The account exists and cannot be taken back by a ledger outage; the journal keeps the
		// helper's own record of it.
		s.log.Error("api: host.admin_created could not be recorded", "account", in.Account, "err", err)
	}
	writeJSON(w, http.StatusCreated, map[string]string{"account": in.Account})
}

func (s *Server) writeHostAdminRefusal(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrHostAdminClosed):
		writeJSON(w, http.StatusGone, ErrorBody("host_admin_closed", ErrHostAdminClosed.Error()))
	case errors.Is(err, ErrHostAdminExists):
		writeJSON(w, http.StatusConflict, ErrorBody("host_admin_exists", ErrHostAdminExists.Error()))
	default:
		writeJSON(w, http.StatusConflict, ErrorBody("host_admin_busy", ErrHostAdminBusy.Error()))
	}
}

// auditHostAdmin appends the one system-ledger record of the host administrator: who (the product
// administrator's principal), when (the record's time) and the account name. Never the hash.
func (s *Server) auditHostAdmin(ctx context.Context, mc ModuleContext, account string) error {
	return s.st.Mutate(ctx, model.SystemTenantID, func(sc store.Scope) error {
		event, err := sc.Audit().Append(ctx, model.AuditDraft{
			Actor: mc.Principal.Actor(), ActorKind: mc.Principal.ActorKind(),
			Action: "host.admin_created", TargetKind: model.Kind("core.host_account"),
			Meta: map[string]any{"account": account},
		})
		if err != nil {
			return err
		}
		if event.Seq == 0 {
			return store.ErrAuditSpoolFull
		}
		return nil
	})
}
