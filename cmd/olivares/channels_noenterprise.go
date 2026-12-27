//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"strings"

	"github.com/olivaresai/olivares/cmd/olivares/internal/mcpgateway"
	mcpc "github.com/olivaresai/olivares/connectors/mcp"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
)

// Channels, the inbox, handoffs and protocol bindings are part of
// Olivares AI Engineer. Below it the boot composes no communication plane: no K3
// activation or keyring custody is read, sessions keep their required credential,
// authority and outbox ports with K3 off, server-info reports communication_ready false, the MCP
// gateway refuses a durable task or subscription block. A local K3 keyring an earlier
// release stored is backed up and restored, never opened.
// communicationboot.go is the licensed build's composition.

// errChannelsEdition refuses a K3 configuration below Engineer.
var errChannelsEdition = errors.New("channels, durable MCP tasks and protocol bindings are part of Olivares AI Engineer")

// communicationBootState holds no K3 state below Engineer.
type communicationBootState struct{} //nolint:unused // used by cmd/olivares/communicationboot.go (//go:build enterprise)

// communicationComposition is the licensed build's K3 composition; below Engineer
// nothing composes one, so engines and boots hold a nil one.
type communicationComposition struct{}

// configureCommunication reads no K3 activation or custody below Engineer. A set K3
// variable is reported once, so an operator learns why it does nothing.
func (b *bootState) configureCommunication(context.Context) error {
	for _, name := range []string{envCommunicationActivation, envCommunicationContentKeyringFile, envCommunicationCursorKeyringFile} {
		if strings.TrimSpace(osGetenv(name)) != "" {
			b.log.Warn("sessions: "+errChannelsEdition.Error()+"; the variable is ignored", "env", name)
		}
	}
	return nil
}

// prepareCommunicationCustody prepares no local K3 custody below Engineer.
func (b *bootState) prepareCommunicationCustody(context.Context) {}

// bindCommunicationSealer binds no content sealer below Engineer.
func (b *bootState) bindCommunicationSealer() error { return nil }

// rebindLocalCommunicationSealer binds no content sealer below Engineer.
func (b *bootState) rebindLocalCommunicationSealer() {}

// adoptLocalCommunicationCustody creates no local K3 custody below Engineer.
func (b *bootState) adoptLocalCommunicationCustody(context.Context) {}

// composeCommunication composes no communication plane below Engineer. It binds the
// outbox authority sessions require on every boot, with no K3 lane: work and protocol
// events drain, and a communication or unclassified event stays unclaimed.
func (b *bootState) composeCommunication(context.Context) error {
	b.set.sessions.WorkOutboxAuthority = newCommunicationOutboxAuthority(b.set.sessions)
	return nil
}

// protocolChannelReader is no channel reader below Engineer: the protocol local
// resource resolver answers a channel selector as unavailable.
func protocolChannelReader(*sessions.Module) protocolChannelLocalResourceReader { return nil }

// proveCommunicationStore has no K3 store to prove below Engineer.
func (b *bootState) proveCommunicationStore(context.Context) {}

// communicationReadyProbe answers server-info's communication_ready: false below Engineer.
func (b *bootState) communicationReadyProbe() func(context.Context) bool {
	return func(context.Context) bool { return false }
}

// useCommunicationPump attaches no K3 lane to the work outbox pump below Engineer.
func (b *bootState) useCommunicationPump(*workOutboxPump) {}

// bindMCPDurableTaskUpstream has no durable task adapter to bind below Engineer.
func bindMCPDurableTaskUpstream(mcpc.DurableTaskStore, string) error { return nil }

// wireMCPDurableTaskBindings has no durable task adapter to register below Engineer.
func wireMCPDurableTaskBindings(*engine, mcpc.DurableTaskStore, mcpc.Upstream) error { return nil }

// buildMCPSubscriptionLedger refuses a durable subscriptions block below Engineer; an
// omitted block leaves the ledger nil, as in every edition.
func buildMCPSubscriptionLedger(
	_ *engine,
	_ model.TenantID,
	cfg *mcpgateway.DurableSubscriptionsConfig,
	_ string,
) (mcpc.SubscriptionLedger, error) {
	if cfg == nil {
		return nil, nil
	}
	return nil, errChannelsEdition
}

// buildMCPDurableTaskStore refuses a durable tasks block below Engineer; an omitted
// block is the explicit OFF state, as in every edition.
func buildMCPDurableTaskStore(
	_ *engine,
	_ model.TenantID,
	cfg *mcpgateway.DurableTasksConfig,
) (mcpc.DurableTaskStore, error) {
	if cfg == nil {
		return nil, nil
	}
	return nil, errChannelsEdition
}

// readCheckedCommunicationKeyring reads a local K3 keyring for a backup below Engineer.
// A Community server upgraded from a release where channels were Community holds one,
// and what was stored is backed up and restored in every edition. It
// is read with the licensed build's descriptor, permission and size checks
// (channelkeyringfile.go) and sealed under the bundle cipher; opening it needs the
// licensed sealer, so this build carries it unopened and composes no channel from it.
func readCheckedCommunicationKeyring(_, path string) ([]byte, error) {
	return readCommunicationContentKeyring(path)
}
