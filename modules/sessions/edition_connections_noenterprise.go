//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// connectionsBusinessRequired returns HTTP 403 with edition_required because governed connections are part of Olivares AI Business; no connection, grant or credential is read or changed.
func connectionsBusinessRequired(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
	writeJSON(w, http.StatusForbidden, api.EditionRequiredBody(license.EditionBusiness, "Connections are part of Olivares AI Business.", "connections"))
}

// connectionHoldersEditionRequired returns HTTP 403 with edition_required because granting a connection to a person or a group is part of Olivares AI Business; no connection, grant, person, group or credential is read or changed.
func connectionHoldersEditionRequired(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
	writeJSON(w, http.StatusForbidden, api.EditionRefusalBody(api.NewEditionRequired(license.EditionBusiness, "connections", "Granting a connection to a person or a group")))
}

func (m *Module) registerConnectionRoutes(reg api.RouteRegistrar) {
	reg.Handle("GET", "/connections", permRunAdmin, connectionsBusinessRequired)
	reg.Handle("PUT", "/connections/{name}", permRunAdmin, connectionsBusinessRequired)
	reg.Handle("DELETE", "/connections/{name}", permRunAdmin, connectionsBusinessRequired)
	reg.Handle("POST", "/connections/{name}/test", permRunAdmin, connectionsBusinessRequired)
	reg.Handle("PUT", "/connections/{name}/grants/{workspace}", permRunAdmin, connectionsBusinessRequired)
	reg.Handle("DELETE", "/connections/{name}/grants/{workspace}", permRunAdmin, connectionsBusinessRequired)
	// A person or a group as the holder of a connection ({kind} is user or group). These
	// two routes are new in 0.10, so below Business they answer the edition refusal every
	// new route answers (403 edition_required); the six above keep the status their
	// clients know. Same paths and the same permission as the Business build.
	reg.Handle("PUT", "/connections/{name}/subjects/{kind}/{id}", permRunAdmin, connectionHoldersEditionRequired)
	reg.Handle("DELETE", "/connections/{name}/subjects/{kind}/{id}", permRunAdmin, connectionHoldersEditionRequired)
}

// ConnectionTools is the Business surface a session is offered for the connections
// granted to the person who started it, to a group that person is in, or to the
// session's department. Community has none.
func (m *Module) ConnectionTools(context.Context, auth.Principal, model.TenantID) ([]ConnectionTool, error) {
	return nil, nil
}

// CallConnection serves a call to one of those tools and reports whether it took the
// call. Community takes none, so the session tool endpoint answers as before.
func (m *Module) CallConnection(context.Context, auth.Principal, model.TenantID, string, json.RawMessage) (ConnectionOutcome, bool, error) {
	return ConnectionOutcome{}, false, nil
}

// retireConnectionHolder is the retirement's part for the connections held by a removed
// person. Community reads no connection: what a Business build stored stays inert
// here, and the Business build takes the person out of it (connections_enterprise.go).
func retireConnectionHolder(context.Context, store.Scope, model.ID) error { return nil }
