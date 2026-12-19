// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
)

// sftpRoutes mounts the SFTP and SCP access of a folder under
// /v1/m/sessions/workspaces/{ref}/sftp. Both need the rights a terminal needs, so they are registered
// with the terminal's permission. Both answer 404 where this server does not serve it and 403 to a
// person without those rights, which is how the console knows to show nothing.
func (m *Module) sftpRoutes(reg api.RouteRegistrar, folder api.EntityRef) {
	reg.HandleEntity("GET", "/workspaces/{ref}/sftp", permTerminal, folder, m.handleSFTPStatus)
	reg.HandleEntity("POST", "/workspaces/{ref}/sftp", permTerminal, folder, m.handleSFTPConnect)
}

var errSFTPOff = &runErr{http.StatusNotFound, "SFTP and SCP are not available on this server"}

// handleSFTPStatus tells whether this server serves SFTP and SCP for the folder, and where: the user name, the port and the fingerprint of the host key a client should compare. It answers 404 where the server does not serve it, because the listener is off or the host cannot confine a child to the folder, and 403 to a person without the folder's write, create and erase rights.
func (m *Module) handleSFTPStatus(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if !m.sftpAllowed(w, r, mc) {
		return
	}
	s := m.sftp.Load()
	if s == nil {
		writeRunErr(w, r, errSFTPOff)
		return
	}
	writeJSON(w, http.StatusOK, sftpStatusDTO{HostKey: s.fingerprint(), Port: s.port(), User: sftpUser})
}

// handleSFTPConnect issues a short-lived credential to copy files in and out of the folder with sftp or scp, and answers with the private key, shown once and never kept. It needs the folder's read, write, create and erase rights, the ones a terminal needs, and the credential only reads in a folder mounted read-only; the same rights are asked again at every connection and every thirty seconds of an open session, so a revoked right ends it. It needs the deployment's step-up, so an API token is refused, and each credential is recorded in the audit ledger.
func (m *Module) handleSFTPConnect(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if !m.sftpAllowed(w, r, mc) {
		return
	}
	s := m.sftp.Load()
	if s == nil {
		writeRunErr(w, r, errSFTPOff)
		return
	}
	if !auth.StepUpSatisfied(r.Context(), mc.Principal) {
		if api.WriteStepUpPolicyUnavailable(w, auth.StepUpRefusal(r.Context(), mc.Principal)) {
			return
		}
		writeJSON(w, http.StatusForbidden, api.ErrorBody("step_up_required",
			"SFTP needs the step-up this deployment requires; complete it and retry"))
		return
	}
	ws, err := m.resolveLaunchWorkspace(r.Context(), mc.Tenant, chi.URLParam(r, "ref"))
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	if ws == nil {
		writeRunErr(w, r, badRequest("SFTP needs a folder"))
		return
	}
	defer ws.close()
	readOnly := ws.mountMode == mountRO
	var (
		cred *sftpCredential
		key  string
	)
	if !readOnly {
		// Writable SFTP sessions can overwrite and delete files in the folder. Ask the
		// legal holds under the store's disposition barrier before issuing a writable
		// credential. Read-only folders start sftp-server -R and destroy nothing.
		err = m.underLegalHolds(r.Context(), mc.Tenant, "sftp-connect", func(ctx context.Context) error {
			if err := m.guardFolderTreeHold(ctx, mc.Tenant, ws); err != nil {
				return err
			}
			if !mc.Principal.UserID.IsZero() {
				if err := m.guardSubjectsHold(ctx, mc.Tenant, [][2]string{{holdSubjectUser, mc.Principal.UserID.String()}}, "the folder",
					"a legal hold covers this person; writable SFTP access is refused until the hold is released"); err != nil {
					return err
				}
			}
			holdWindow("sftp-connect", "destroy")
			var ierr error
			cred, key, ierr = s.issue(ctx, mc, ws, false)
			return ierr
		})
	} else {
		cred, key, err = s.issue(r.Context(), mc, ws, true)
	}
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, sftpCredentialDTO{
		ExpiresAt:  cred.expires.UTC().Format(time.RFC3339),
		ExpiresIn:  int(sftpCredentialTTL / time.Second),
		HostKey:    s.fingerprint(),
		Port:       s.port(),
		PrivateKey: key,
		ReadOnly:   cred.readOnly,
		User:       sftpUser,
	})
}

// sftpAllowed is the door of both routes: the folder's content read (sftp-server reads the files)
// and the write, create and erase rights a terminal needs, or the answer is written. A person who may only read gets no SFTP:
// sftp-server reads the host's system files (/etc/passwd and /etc/group among them), and its reads
// pass neither the size limit nor the DLP posture the file API applies, so it would read more than
// that person may.
func (m *Module) sftpAllowed(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) bool {
	if !m.workspaceAllowed(w, r, mc, permWsContent, auth.TrusteeRead) {
		return false
	}
	for _, right := range terminalRights {
		if !m.workspaceAllowed(w, r, mc, permWsWrite, right) {
			return false
		}
	}
	return true
}

// sftpStatusDTO is the answer of GET /workspaces/{ref}/sftp: where to connect. Its fields are
// in the order of their keys, the order the map it replaces was written in.
type sftpStatusDTO struct {
	HostKey string `json:"host_key"`
	Port    int    `json:"port"`
	User    string `json:"user"`
}

// sftpCredentialDTO is the answer of POST /workspaces/{ref}/sftp: a credential for the
// folder, shown once (Cache-Control: no-store).
type sftpCredentialDTO struct {
	ExpiresAt  string `json:"expires_at"`
	ExpiresIn  int    `json:"expires_in"`
	HostKey    string `json:"host_key"`
	Port       int    `json:"port"`
	PrivateKey string `json:"private_key"`
	ReadOnly   bool   `json:"read_only"`
	User       string `json:"user"`
}
