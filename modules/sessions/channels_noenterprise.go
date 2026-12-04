//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Channels, the inbox, handoffs, decision requests and protocol bindings (EDITIONS K3)
// are part of Olivares AI Engineer. Below it the sessions module keeps their tables
// registered (communication_schema.go, channel_schema.go), so a binary swap finds every table, and holds no channel
// behavior: every route answers 403 edition_required, a workspace gets no channel guard and
// nothing publishes into a channel. Retirement still revokes a channel grant that names
// the account (retirement.go): who may act stays decided the same way in every build.

// channelsTitle names the capability in the edition refusal.
const channelsTitle = "Messaging between agents and people"

// errChannelsEditionRequired is the refusal of a channel act below Engineer.
var errChannelsEditionRequired = api.NewEditionRequired(license.EditionEngineer, "channels", channelsTitle)

// channelsEditionRequired returns HTTP 403 with edition_required because channels, the inbox, handoffs, decision requests and protocol bindings are part of Olivares AI Engineer; nothing is read or changed.
func channelsEditionRequired(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
	writeJSON(w, http.StatusForbidden, api.EditionRefusalBody(errChannelsEditionRequired))
}

// communicationRoutes mounts the channel routes of the licensed build, with the same
// methods, paths and permissions and in the same order, each answering the refusal above.
func (m *Module) communicationRoutes(reg api.RouteRegistrar) {
	reg.Handle("GET", "/channels", permChannelRead, channelsEditionRequired)
	reg.Handle("GET", "/inbox", permDeliveryRead, channelsEditionRequired)
	reg.Handle("POST", "/channels", permChannelWrite, channelsEditionRequired)
	reg.Handle("PATCH", "/channels", permChannelAdmin, channelsEditionRequired)
	reg.Handle("GET", "/channels/administration", permChannelAdmin, channelsEditionRequired)
	reg.Handle("GET", "/channels/{id}/grants", permChannelAdmin, channelsEditionRequired)
	reg.Handle("GET", "/channels/{id}", permChannelRead, channelsEditionRequired)
	reg.Handle("POST", "/channels/{id}/grants", permChannelAdmin, channelsEditionRequired)
	reg.Handle("POST", "/channels/{id}/grants/{grant_id}/revoke", permChannelAdmin, channelsEditionRequired)
	reg.Handle("POST", "/messages/send", permMessageSendWrite, channelsEditionRequired)
	reg.Handle("GET", "/messages/{id}", permMessageRead, channelsEditionRequired)
	reg.Handle("GET", "/deliveries/{id}", permDeliveryRead, channelsEditionRequired)
	reg.Handle("GET", "/inbox/handoffs", permDeliveryRead, channelsEditionRequired)
	reg.Handle("GET", "/deliveries/{id}/handoff", permDeliveryRead, channelsEditionRequired)
	reg.Handle("GET", "/inbox/cursors/personal/{recipient}", permDeliveryRead, channelsEditionRequired)
	reg.Handle("PUT", "/inbox/cursors/personal/{recipient}", permDeliveryWrite, channelsEditionRequired)
	reg.Handle("POST", "/deliveries/{id}/ack", permDeliveryWrite, channelsEditionRequired)
	reg.Handle("POST", "/handoffs", permMessageSendWrite, channelsEditionRequired)
	reg.Handle("POST", "/handoffs/{id}/responses", permHandoffResponseWrite, channelsEditionRequired)
	reg.Handle("POST", "/decision-requests/{id}/responses", permDecisionRequestWrite, channelsEditionRequired)
}

// protocolBindingRoutes mounts the protocol binding routes of the licensed build, with the
// same methods, paths and permissions and in the same order, each answering the refusal above.
func (m *Module) protocolBindingRoutes(reg api.RouteRegistrar) {
	reg.Handle("GET", "/protocol-binding-specs", permProtocolBindingRead, channelsEditionRequired)
	reg.Handle("POST", "/protocol-binding-specs", permProtocolBindingWrite, channelsEditionRequired)
	reg.Handle("GET", "/protocol-binding-specs/{id}", permProtocolBindingRead, channelsEditionRequired)
	reg.Handle("POST", "/protocol-binding-specs/{id}/activate", permProtocolBindingAdmin, channelsEditionRequired)
	reg.Handle("POST", "/protocol-binding-specs/{id}/disable", permProtocolBindingAdmin, channelsEditionRequired)
	reg.Handle("GET", "/protocol-bindings", permProtocolBindingRead, channelsEditionRequired)
	reg.Handle("GET", "/protocol-bindings/{id}", permProtocolBindingRead, channelsEditionRequired)
	reg.Handle("POST", "/protocol-bindings/{id}/reconcile", permProtocolBindingWrite, channelsEditionRequired)
}

// initializeCommunicationWorkspace writes no channel guard below Engineer. The licensed
// build's boot reconciles the guards of workspaces that have none.
func initializeCommunicationWorkspace(context.Context, store.WorkspaceInitializationScope) error {
	return nil
}

// prepareWorkflowCommunicationEvidence refuses: below Engineer nothing publishes into a
// channel, so no replay plan names a publish.
func (m *Module) prepareWorkflowCommunicationEvidence(context.Context, model.TenantID, model.ID, ProtocolReplayPublish) error {
	return errChannelsEditionRequired
}
