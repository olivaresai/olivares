// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
)

// The census of the doors to a session's content, derived from the published operations.
//
// A session belongs to the person who started it (the session owner rule, modules/sessions
// reachesRun). Every published operation of the modules that can name a session (sessions,
// evals, knowledge, gitpublish) is classified here, by its own row or by the row of its path
// family. The sandbox's doors are not in the Community document: the Community build does not
// carry the sandbox, and the licensed build holds its replay and compare with
// TestColleagueCannotReplayOrSampleAnotherPersonsSession and its stored runs and comparisons
// with TestAColleagueDoesNotReadTheStoredReplayOfAnotherPersonsSession. Nor are the doors of
// privileged-session recording (Business): the Community build does not carry it either, and
// its recordings are read only under recording:session:admin in the licensed build.
//
//	doorAsks       it asks the session owner rule; the tests that hold it are named
//	doorOwnRule    it keeps a rule of its own, said in why; a test that holds it is named
//	doorDoesNotAsk it reaches a session's content and asks neither; its follow-up is named
//	doorNoSession  it names no session
//
// TestEveryPublishedOperationThatNamesASessionIsClassified reads the complete module document
// the binary builds from the routes its modules register (moduleOpenAPIDocument: the stable and
// the beta operations of every edition; the committed openapi.json and openapi.beta.json are the
// Community projections of its two halves) and fails when: an operation has no row; a row
// matches no operation; an operation under a doorNoSession family carries a parameter or
// body field that names a session and has no row of its own; a named test is not declared;
// a doorDoesNotAsk row names no follow-up. So a new operation, or a new session reference on
// an existing one, is classified before it merges, and a removed row is noticed.
//
// What the document cannot show stays a limit: a body field a route reads without
// publishing it. POST /v1/m/sessions/runs reads from_checkpoint that way, which is why that
// operation has its own row.

type doorClass string

const (
	doorAsks       doorClass = "asks the session owner rule"
	doorOwnRule    doorClass = "keeps a rule of its own"
	doorDoesNotAsk doorClass = "does not ask the owner rule"
	doorNoSession  doorClass = "names no session"
)

// sessionDoor is one row: op is "METHOD /path" for one operation, or a path for every
// operation at or under it (the longest matching path wins; an operation's own row wins
// over any family).
type sessionDoor struct {
	op    string
	class doorClass
	held  string // doorAsks, doorOwnRule: the tests; doorDoesNotAsk: the follow-up
	why   string
}

var sessionDoors = []sessionDoor{
	{"/v1/m/evals/monitor", doorAsks, "TestColleagueCannotReplayOrSampleAnotherPersonsSession, TestTheLiveReadersAskTheSessionOwnerRule", "samples the sessions its caller reaches (sessions.SampleLiveFor)"},
	{"/v1/m/evals/scorecards", doorNoSession, "", "aggregates the evals module's own runs (scorecards.go reads evals.run), whose outputs their caller supplies; the monitor's per-session results are core evaluation results, which no published operation reads"},
	{"/v1/m/evals/runs", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"/v1/m/evals/ab", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"POST /v1/m/evals/baselines", doorNoSession, "", "run_ref names a run of an evaluation suite (modules/evals/baselines.go), not a session"},
	{"/v1/m/evals/calibration", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"/v1/m/evals/gate", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"/v1/m/evals/suites", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"POST /v1/m/gitpublish/targets/{id}/pushes", doorAsks, "TestSessionRunPublishesOnlyForItsLauncherOrARunAdministrator, TestAnotherPersonsRunAnswersAsAMissingRun, TestReachesRunIsTheSessionOwnerRule", "session_run is asked the owner rule (sessions.ReachesRun)"},
	{"POST /v1/m/gitpublish/targets/{id}/ships", doorAsks, "TestSessionRunPublishesOnlyForItsLauncherOrARunAdministrator, TestReachesRunIsTheSessionOwnerRule", "session_run is asked the owner rule (sessions.ReachesRun)"},
	{"/v1/m/gitpublish/targets", doorNoSession, "", "a publication target and its approvals; the two operations that name a session have their own rows"},
	{"/v1/m/gitpublish/bindings", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"/v1/m/gitpublish/intents", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"/v1/m/knowledge/memory", doorOwnRule, "TestColleagueReachesNoSessionMemoryOfAnotherPersonByAnyRoute, TestMemoryUserScopeIsTheCallersOwn", "session_ref is a namespace a client names, held by the person rule (memory_reach.go); knowledge:memory:admin reaches every person's memory without oversight, a known administrative right"},
	{"POST /v1/m/knowledge/kbs/{id}/query", doorNoSession, "", "session_ref is written on the retrieval's lineage record (modules/knowledge/query.go); the query reads the knowledge base, not a session"},
	{"POST /v1/m/knowledge/data-products", doorNoSession, "", "owner_ref names the data product's owner, not a session"},
	{"PUT /v1/m/knowledge/data-products/{id}", doorNoSession, "", "owner_ref names the data product's owner, not a session"},
	{"/v1/m/knowledge/kbs", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"/v1/m/knowledge/data-products", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"/v1/m/knowledge/context-policies", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"/v1/m/knowledge/dlp", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"/v1/m/knowledge/documents", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"/v1/m/knowledge/label-clearances", doorNoSession, "", "the source labels an administrator clears an identity for; its published path, query and body name no session"},
	{"/v1/m/knowledge/labels", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"/v1/m/knowledge/lineage", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"/v1/m/knowledge/prompts", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"/v1/m/knowledge/scans", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"/v1/m/knowledge/sources", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"GET /v1/m/sessions/runs", doorAsks, "TestEditorCannotReadColleagueRunOutput", "the list is filtered by readableRuns"},
	{"POST /v1/m/sessions/runs", doorAsks, "TestAForkAsksWhoLaunchedTheSessionNotWhoHoldsItsClaim, TestColleagueCannotImportAnotherPersonsConversation, TestAMissingAndAnotherPersonsConversationAnswerTheSameNotFound, TestColleagueCannotImportTheConversationOfARemovedSession", "a launch from another session's checkpoint or conversation asks who launched it (CreateRunParams.launched, conversationOpenTo)"},
	{"PUT /v1/m/sessions/runs/{ref}/peers", doorAsks, "TestWhoseSessionAPeerSendReachesByEverySenderTargetBranchAndOversight, TestASessionAnAdministratorResumedReachesItsLaunchersSessionsNotTheAdministrators, TestAPeerLinkIsStoredOnlyWhenItsSendsDeliver, TestColleagueCannotChooseAnotherPersonsSessionAsAPeer", "the run by the owner gate, each named peer by sessionPeerReached and peerLinkDelivers; the send by peerDelivers"},
	{"/v1/m/sessions/runs/{ref}", doorAsks, "TestEveryRouteOnOneSessionRefusesAColleague, TestColleagueCannotActOnAnotherPersonsSessionOnASharedLogin", "every route on one run passes the owner gate (ownedRunRoutes)"},
	{"/v1/m/sessions/cockpit", doorOwnRule, "TestTheCockpitListsOnlyThePersonsOwnSessionsInWork", "the caller's own sessions in work and nothing else, an administrator's included, with or without oversight: the launcher's account is the caller's (runs_in_work.go)"},
	{"/v1/m/sessions/live", doorAsks, "TestEditorCannotReadColleagueRunOutput, TestEveryRouteOnOneSessionRefusesAColleague", "observed rows are read by readableRuns"},
	{"/v1/m/sessions/stream", doorAsks, "TestEditorCannotReadColleagueRunOutput", "the stream is filtered by readableRuns"},
	{"/v1/m/sessions/conversation-candidates", doorAsks, "TestColleagueCannotImportAnotherPersonsConversation, TestTheLauncherImportsTheirConversationAfterTheSessionIsRemoved, TestAConversationWhoseRecordNamesNoOwnerIsImportedByNobody, TestAConversationNoSessionRecordedIsNotImportedFromAnAccountSeveralPeopleShare, TestAnUnrecordedConversationOnAPersonsOwnAccountIsStillImported", "a conversation a session had is offered to that session's launcher (conversationOpenTo)"},
	{"/v1/m/sessions/usage", doorOwnRule, "TestRunUsage_ReadsOnlyTheRunsTheCallerMayRead", "usage totals, no transcript: each person totals their own runs, the administrator included below Engineer; per-person totals need the Engineer usage of others (runtime_usage_read.go)"},
	{"POST /v1/m/sessions/work-items", doorAsks, "TestColleagueCannotPutWorkInAnotherPersonsSessionInbox", "an item given to a session asks the owner rule (refuseUnreachedSessionOwner)"},
	{"POST /v1/m/sessions/work-items/{id}/assignments", doorAsks, "TestColleagueCannotPutWorkInAnotherPersonsSessionInbox, TestAnAdministratorDoesNotReassignTheWorkOfAnotherPersonsSessionToReadIt", "an item assigned to a session asks the owner rule (refuseUnreachedSessionOwner); an item a session owns is reassigned only by a caller who reaches that session (refuseUnreachedSessionWorkItem)"},
	{"GET /v1/m/sessions/work-items/{id}/session-attachments", doorAsks, "TestWorkSessionAttachmentsRespectBothPeopleAndPreserveOwnership", "an attachment is visible to a caller who reaches both the work item and the session"},
	{"PUT /v1/m/sessions/work-items/{id}/session-attachments/{ref}", doorAsks, "TestWorkSessionAttachmentsRespectBothPeopleAndPreserveOwnership", "attaching requires item assignment and session action on these two records"},
	{"DELETE /v1/m/sessions/work-items/{id}/session-attachments/{ref}", doorAsks, "TestWorkSessionAttachmentsRespectBothPeopleAndPreserveOwnership", "detaching requires the same item and session permissions as attaching"},
	{"GET /v1/m/sessions/work-items", doorAsks, "TestAColleagueDoesNotReadTheWorkItemsOfAnotherPersonsSession, TestTheLauncherReadsTheirSessionsWorkItems, TestAWorkItemOwnedByAPersonKeepsItsRule, TestTheListPagingOfASessionsWorkItemTellsNothingToWhoDoesNotReachIt", "leaves out the items a session owns whose session its caller does not reach (withoutUnreachedSessionWork), and pages only the items it serves (readReachedPage); an item a person or an agent owns keeps its rule"},
	{"GET /v1/m/sessions/work-items/{id}", doorAsks, "TestAColleagueDoesNotReadTheWorkItemsOfAnotherPersonsSession, TestTheLauncherReadsTheirSessionsWorkItems", "an item a session owns whose session its caller does not reach answers as an item that does not exist (refuseUnreachedSessionWorkItem)"},
	{"GET /v1/m/sessions/work-items/{id}/dependencies", doorAsks, "TestAColleagueDoesNotReadTheWorkItemsOfAnotherPersonsSession, TestTheLauncherReadsTheirSessionsWorkItems", "an item a session owns whose session its caller does not reach answers as an item that does not exist (refuseUnreachedSessionWorkItem)"},
	{"GET /v1/m/sessions/work-items/{id}/acceptance", doorAsks, "TestAColleagueDoesNotReadTheWorkItemsOfAnotherPersonsSession, TestTheLauncherReadsTheirSessionsWorkItems", "an item a session owns whose session its caller does not reach answers as an item that does not exist (refuseUnreachedSessionWorkItem)"},
	{"GET /v1/m/sessions/work-items/{id}/events", doorAsks, "TestAColleagueDoesNotReadTheWorkItemsOfAnotherPersonsSession, TestTheLauncherReadsTheirSessionsWorkItems", "an item a session owns whose session its caller does not reach answers as an item that does not exist (refuseUnreachedSessionWorkItem)"},
	{"GET /v1/m/sessions/work-items/{id}/lease", doorAsks, "TestAColleagueDoesNotReadTheWorkItemsOfAnotherPersonsSession, TestTheLauncherReadsTheirSessionsWorkItems", "an item a session owns whose session its caller does not reach answers as an item that does not exist (refuseUnreachedSessionWorkItem)"},
	{"/v1/m/sessions/work-items", doorOwnRule, "TestColleagueCannotPutWorkInAnotherPersonsSessionInbox", "the work kernel: items, leases and acceptance of a workspace under the sessions:work and sessions:lease permissions; a lease names its holder session, which the session's own credential proves; the owners user and agent name no session"},
	{"GET /v1/m/sessions/leases", doorAsks, "TestTheRecordsOfASessionsWorkItemKeepTheSessionOwnerRule, TestTheListPagingOfASessionsWorkItemTellsNothingToWhoDoesNotReachIt", "lists the leases of a workspace under sessions:lease:read, leaving out the leases of the items a session owns whose session its caller does not reach (withoutUnreachedSessionLeases), and pages only the leases it serves (readReachedPage); holder_sid is a filter"},
	{"GET /v1/m/sessions/decisions", doorAsks, "TestTheRecordsOfASessionsWorkItemKeepTheSessionOwnerRule, TestASessionReadsOnlyTheDecisionsOfTheSessionsItReaches, TestTheListPagingOfASessionsWorkItemTellsNothingToWhoDoesNotReachIt, TestASessionsDecisionPagingTellsNothingOfTheSessionsItDoesNotReach", "leaves out the decisions of the items a session owns whose session its caller does not reach (withoutUnreachedSessionRecords), and pages only the decisions it serves (readReachedPage)"},
	{"GET /v1/m/sessions/decisions/{id}", doorAsks, "TestTheRecordsOfASessionsWorkItemKeepTheSessionOwnerRule, TestASessionReadsOnlyTheDecisionsOfTheSessionsItReaches", "a decision of an item a session owns whose session its caller does not reach answers as a decision that does not exist (refuseUnreachedSessionWorkItem)"},
	{"/v1/m/sessions/decisions", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"/v1/m/sessions/work-events", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"GET /v1/m/sessions/work-stream", doorAsks, "TestTheRecordsOfASessionsWorkItemKeepTheSessionOwnerRule, TestAnOrchestrationCredentialReadsTheRecordsOfItsSessionsWorkItems", "leaves out the events of the items a session owns whose session its caller does not reach; the cursor moves past them"},
	{"POST /v1/m/sessions/messages/send", doorOwnRule, "TestADirectNoticeToASessionWhoseLauncherIsOutsideTheChannelIsRefused, TestAChannelMembersSessionReceivesADirectNotice, TestTheSendersOwnSessionReceivesTheirDirectNotice, TestANoticeToASessionOnAnotherPersonsOwnLoginIsRefused, TestASessionRecipientWithNoLauncherAnswerIsRefusedAtTheLock", "a direct notice reaches a session by grant on both sides: the sender may send on the channel and the session's launcher may receive on it; a person's own session is always reachable by them; a session on a person's own login is that person's only; any other session answers the not-found of one that is not there"},
	{"POST /v1/m/sessions/handoffs", doorOwnRule, "TestAHandoffOfferNeedsTheRecipientLaunchersGrantAndKeepsItsAnswerStep", "a handoff offer to a session recipient: the same recipient rule as a direct notice, with an answer step"},
	{"/v1/m/sessions/handoffs", doorOwnRule, "TestCommunicationMessagingFreshHTTP", "the answer to a handoff offer is its recipient's; an accepted handoff moves a work item to its recipient, which can be a session (the offer follows the recipient rule of a direct notice)"},
	{"/v1/m/sessions/messages", doorOwnRule, "TestCommunicationMessagingFreshHTTP", "a message is read by a principal the channel's grants admit (K3)"},
	{"/v1/m/sessions/channels", doorOwnRule, "TestCommunicationMessagingFreshHTTP", "a channel and its grants under the sessions:channel permissions; a grant's subject can be a session (K3)"},
	{"/v1/m/sessions/deliveries", doorOwnRule, "TestCommunicationMessagingFreshHTTP", "a delivery is read and acknowledged by its exact recipient (K3)"},
	{"/v1/m/sessions/inbox", doorOwnRule, "TestCommunicationMessagingFreshHTTP", "a recipient's own deliveries and cursor (K3)"},
	{"/v1/m/sessions/decision-requests", doorOwnRule, "TestCommunicationMessagingFreshHTTP", "answered by the recipient of the request (K3)"},
	{"/v1/m/sessions/protocol-bindings", doorOwnRule, "TestCommunicationMessagingFreshHTTP", "protocol bindings of a workspace under the sessions:protocol-binding permissions; owner_kind and owner_ref filter by the binding's owner (K3)"},
	{"/v1/m/sessions/protocol-binding-specs", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"/v1/m/sessions/shares", doorOwnRule, "TestCommunityRefusesSessionSharing", "a share of a session is Olivares AI Business: the Community build answers every operation 403 edition_required naming Business before anything is read; the licensed build's overlay serves them under the Business license"},
	{"/v1/m/sessions/share-links", doorNoSession, "", "the folder share-link policy names no session; the Community build answers it 403 edition_required naming Business (TestCommunityRefusesSessionSharing)"},
	{"/v1/m/sessions/workspaces", doorOwnRule, "TestTerminalAPIHidesATerminalFromAnotherPerson", "a registered folder: its files under the folder's rights (workspaceRight); a terminal there is its opener's only (terminal.go)"},
	{"/v1/m/sessions/workspace-candidates", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"/v1/m/sessions/engine-keys", doorNoSession, "", "the engine's environment key offered to the caller's own account; it names a tool, not a session"},
	{"/v1/m/sessions/provider-accounts", doorNoSession, "", "a tool account under the account rules (ownerAccess); it names an account, not a session"},
	{"/v1/m/sessions/provider-profiles", doorNoSession, "", "a provider profile under the account rules (requireProfileAccess); it names a profile, not a session"},
	{"/v1/m/sessions/provider-presets", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"/v1/m/sessions/provider-source-bindings", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"/v1/m/sessions/providers", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"/v1/m/sessions/quick-commands", doorNoSession, "", "a person's own saved prompts; its published path, query and body name no session; this test fails it if one appears"},
	{"/v1/m/sessions/templates", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"/v1/m/sessions/connections", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"/v1/m/sessions/tool-rings", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"/v1/m/sessions/git-attribution-settings", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"/v1/m/sessions/limit-resume-settings", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"/v1/m/sessions/personal-folders-settings", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"/v1/m/sessions/push", doorNoSession, "", "the caller's own Web Push devices"},
	{"/v1/m/sessions/email", doorNoSession, "", "the signed-in caller's own account address for session mail (session_mail.go handleEmail); it reads no session, and its path, query and body name none"},
	{"/v1/m/sessions/restrictions", doorNoSession, "", "stored restrictions that hold without a license; its published path, query and body name no session; this test fails it if one appears"},
	{"/v1/m/sessions/source-items", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"POST /v1/m/sessions/tool-file-masks/give-up", doorOwnRule, "TestGiveUpRunMaskRecordsAuditEvent", "gives up the pending tool-file mask of a named run under tenant administration (handleGiveUpRunMask checks mayUseSecretEnv)"},
	{"POST /v1/m/sessions/forwarded-variables/mask", doorNoSession, "", "masks values of named server environment variables across shared tool homes under tenant administration (mayUseSecretEnv); its path, query and body name no session"},
	{"/v1/m/sessions/tools", doorNoSession, "", "its published path, query and body name no session; this test fails it if one appears"},
	{"/v1/m/sessions/bridges", doorOwnRule, "TestBridgeEngineerCrossUserDeniedBusinessAllowed, TestBridgeCreateVerifiesRunExistenceAndOwnership", "owner-scoped thread bridges; cross-owner access and --all listing require sessions:bridge:admin (modules/sessions/bridge_api.go)"},
	{"/v1/m/sessions/schedules", doorOwnRule, "TestScheduleAPICRUDOwnershipAndRunNow, TestScheduleAPIAdminCannotImpersonateOwnerAndAgentIdentityRefused", "owner-scoped session schedules; cross-owner access and --all listing require sessions:schedule:admin (modules/sessions/schedule_api.go)"},
	{"/v1/m/sessions/network-folders", doorNoSession, "", "tenant-scoped SMB/NFS network folder registrations; its published path, query and body name no session; this test fails it if one appears"},
}

// sessionDoorsByName are the operations that deliver into a session a request names. Each
// keeps a row of its own that asks the owner rule or keeps a rule of its own, with the test
// of its refusal named: the class of its family never answers for it, and a row that is
// removed or goes back to «does not ask» fails here by the operation's name.
var sessionDoorsByName = map[string]string{
	"POST /v1/m/sessions/messages/send": "TestADirectNoticeToASessionWhoseLauncherIsOutsideTheChannelIsRefused",
	"POST /v1/m/sessions/handoffs":      "TestAHandoffOfferNeedsTheRecipientLaunchersGrantAndKeepsItsAnswerStep",
}

// sessionDoorModules are the modules whose operations can name a session.
var sessionDoorModules = []string{"sessions", "evals", "knowledge", "gitpublish"}

// sessionReferenceNames are the parameter and body field names that name a session, a run,
// its conversation, its checkpoint or its peers in the published operations.
var sessionReferenceNames = map[string]bool{
	"run": true, "run_ref": true, "run_refs": true, "session_run": true, "session_ref": true, "session_id": true,
	"live_ref": true, "sid": true, "to_sid": true, "holder_sid": true, "holder_run_ref": true,
	"peers": true, "peers_rule": true, "from_checkpoint": true, "import_conversation_id": true,
	"conversation_id": true, "recipient": true, "owner_kind": true, "owner_ref": true,
	"source_run": true, "handoff_of": true,
}

var (
	doorTestName        = regexp.MustCompile(`Test[A-Za-z0-9_]+`)
	doorTestDeclaration = regexp.MustCompile(`(?m)^func (Test[A-Za-z0-9_]+)\(t \*testing\.T\)`)
)

// publishedSessionOperations reads the complete module document the binary builds (stable and
// beta operations alike) and returns, for every operation of sessionDoorModules, the session
// reference names its parameters and JSON request body carry. The committed documents are the
// Community projection, which leaves out the paid modules' doors this census also holds.
func publishedSessionOperations(t *testing.T) map[string][]string {
	t.Helper()
	built, err := moduleOpenAPIDocument()
	if err != nil {
		t.Fatalf("build the complete module OpenAPI document: %v", err)
	}
	raw, err := json.Marshal(built)
	if err != nil {
		t.Fatalf("encode the complete module OpenAPI document: %v", err)
	}
	var doc struct {
		Paths      map[string]map[string]json.RawMessage `json:"paths"`
		Components struct {
			Schemas    map[string]any            `json:"schemas"`
			Parameters map[string]map[string]any `json:"parameters"`
		} `json:"components"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("decode the complete module OpenAPI document: %v", err)
	}
	var walk func(schema any, seen map[string]bool, out map[string]bool)
	walk = func(schema any, seen map[string]bool, out map[string]bool) {
		s, ok := schema.(map[string]any)
		if !ok {
			return
		}
		if ref, ok := s["$ref"].(string); ok {
			name := ref[strings.LastIndex(ref, "/")+1:]
			if seen[name] {
				return
			}
			next := map[string]bool{name: true}
			for k := range seen {
				next[k] = true
			}
			walk(doc.Components.Schemas[name], next, out)
			return
		}
		for _, key := range []string{"allOf", "oneOf", "anyOf"} {
			if list, ok := s[key].([]any); ok {
				for _, sub := range list {
					walk(sub, seen, out)
				}
			}
		}
		walk(s["items"], seen, out)
		if props, ok := s["properties"].(map[string]any); ok {
			for name, sub := range props {
				out[name] = true
				walk(sub, seen, out)
			}
		}
	}
	parameterNames := func(raw json.RawMessage, out map[string]bool) {
		var params []map[string]any
		if len(raw) == 0 || json.Unmarshal(raw, &params) != nil {
			return
		}
		for _, p := range params {
			if ref, ok := p["$ref"].(string); ok {
				p = doc.Components.Parameters[ref[strings.LastIndex(ref, "/")+1:]]
			}
			if name, ok := p["name"].(string); ok {
				out[name] = true
			}
		}
	}
	ops := map[string][]string{}
	for path, item := range doc.Paths {
		module := ""
		for _, m := range sessionDoorModules {
			if strings.HasPrefix(path, "/v1/m/"+m+"/") {
				module = m
			}
		}
		if module == "" {
			continue
		}
		for method, rawOp := range item {
			switch method {
			case "get", "post", "put", "patch", "delete":
			default:
				continue
			}
			names := map[string]bool{}
			parameterNames(item["parameters"], names)
			var op struct {
				Parameters  json.RawMessage `json:"parameters"`
				RequestBody struct {
					Content map[string]struct {
						Schema any `json:"schema"`
					} `json:"content"`
				} `json:"requestBody"`
			}
			if err := json.Unmarshal(rawOp, &op); err != nil {
				t.Fatalf("decode %s %s: %v", method, path, err)
			}
			parameterNames(op.Parameters, names)
			walk(op.RequestBody.Content["application/json"].Schema, map[string]bool{}, names)
			var refs []string
			for name := range names {
				if sessionReferenceNames[name] {
					refs = append(refs, name)
				}
			}
			sort.Strings(refs)
			ops[strings.ToUpper(method)+" "+path] = refs
		}
	}
	// The floor proves the walk read the modules' whole surface: 300 operations of the four modules in the licensed
	// build. evals and knowledge (R11) are Engineer: a Community build wires neither
	// (wire_evals_noenterprise.go, wire_knowledge_noenterprise.go) and their registry placeholders publish no
	// operation, so there sessions and gitpublish carry the floor of 273 (measured once the Community export also
	// withholds the seven session template operations with the templates).
	floor := 300
	if !evalsBuilt() {
		for op := range ops {
			if withheldDoorModule(op) {
				t.Errorf("a Community build publishes %s, a module it does not build", op)
			}
		}
		floor = 273
	}
	if len(ops) < floor {
		t.Fatalf("the document lists %d operations of %v, want the modules' whole surface (at least %d)", len(ops), sessionDoorModules, floor)
	}
	return ops
}

// evalsBuilt says whether this build composes the evals module: only the licensed build does
// (evals is Engineer;
// a Community build has its registry placeholder).
func evalsBuilt() bool { return thisEdition.name == "enterprise" }

// withheldDoorModule says whether an operation belongs to a door module only the licensed build composes: evals
// and knowledge (R11), both Engineer; a Community build has their registry placeholders.
func withheldDoorModule(op string) bool {
	return strings.Contains(op, "/v1/m/evals/") || strings.Contains(op, "/v1/m/evals ") ||
		strings.Contains(op, "/v1/m/knowledge/") || strings.HasSuffix(op, "/v1/m/knowledge")
}

// sharingRefusedHere says whether this build's sessions module mounts the sharing routes as the
// edition refusal: only the Community build does; the licensed build's overlay serves them.
func sharingRefusedHere() bool { return thisEdition.name != "enterprise" }

// isSharingDoor says whether a row is one of the sharing families only the Community build publishes.
func isSharingDoor(op string) bool {
	return op == "/v1/m/sessions/shares" || op == "/v1/m/sessions/share-links"
}

func TestEveryPublishedOperationThatNamesASessionIsClassified(t *testing.T) {
	ops := publishedSessionOperations(t)
	own, families := map[string]sessionDoor{}, []sessionDoor{}
	for _, row := range sessionDoors {
		if strings.Contains(row.op, " ") {
			own[row.op] = row
		} else {
			families = append(families, row)
		}
	}
	if len(own)+len(families) != len(sessionDoors) || len(own) == 0 {
		t.Fatalf("a row is listed twice: %d rows, %d operations and %d families", len(sessionDoors), len(own), len(families))
	}
	matched := map[string]bool{}
	for op, refs := range ops {
		if _, ok := own[op]; ok {
			matched[op] = true
			continue
		}
		path := op[strings.Index(op, " ")+1:]
		var family *sessionDoor
		for i := range families {
			f := &families[i]
			if (path == f.op || strings.HasPrefix(path, f.op+"/")) && (family == nil || len(f.op) > len(family.op)) {
				family = f
			}
		}
		if family == nil {
			t.Errorf("%s has no row: say whether it asks the session owner rule (and the test that holds it), keeps a rule of its own, does not ask (and its follow-up), or names no session", op)
			continue
		}
		matched[family.op] = true
		if family.class == doorNoSession && len(refs) != 0 {
			t.Errorf("%s carries %v, which name a session, under the family %s that names none: give the operation its own row", op, refs, family.op)
		}
	}
	for op, refusal := range sessionDoorsByName {
		row, has := own[op]
		if _, published := ops[op]; !published {
			t.Errorf("%s is named as a door into a session and is not a published operation", op)
		}
		if !has || (row.class != doorAsks && row.class != doorOwnRule) || !strings.Contains(row.held, refusal) {
			t.Errorf("%s delivers into a session a request names: it needs its own row, asking the owner rule or keeping a rule of its own, that names %s; its row is %+v", op, refusal, row)
		}
	}
	declaredIn := map[string][]string{} // a test name and the files that declare it
	for _, dir := range []string{".", "../../modules/sessions", "../../modules/knowledge", "../../modules/evals", "../../modules/gitpublish"} {
		// The Community export withholds the evals and knowledge
		// modules whole: a tree without them has no test of theirs to read. A tree that holds
		// them reads them all.
		if _, err := os.Stat(dir); (dir == "../../modules/evals" || dir == "../../modules/knowledge") && errors.Is(err, fs.ErrNotExist) {
			continue
		}
		files, err := filepath.Glob(filepath.Join(dir, "*_test.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("no test files read in %s: %v", dir, err)
		}
		for _, file := range files {
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			rel := filepath.ToSlash(filepath.Join("cmd", "olivares", file))
			for _, m := range doorTestDeclaration.FindAllSubmatch(raw, -1) {
				declaredIn[string(m[1])] = append(declaredIn[string(m[1])], rel)
			}
		}
	}
	const channelState, workService = "modules/sessions/communication_state.go", "modules/sessions/work_service.go"
	carried := func(rel string) bool {
		_, err := os.Stat(filepath.Join("..", "..", filepath.FromSlash(rel)))
		return !os.IsNotExist(err)
	}
	// The exported tree does not carry the test files the export leaves out. Here, in a tree with
	// the manifest, the same names are read as the export will read them (exportShips, the
	// export's own selection), so the number of names the export skips is known before it runs
	// (exportedDoorTestSkips). Only the development tree predicts the Community export: a licensed
	// build's tree is the assembled overlay, not the development git checkout.
	exported := exportedTree()
	predictExport := !exported && !carriesWithheldModules()
	exportCarries := func(string) bool { return true }
	if predictExport {
		shipped := exportShips(t)
		exportCarries = func(rel string) bool { return shipped[rel] }
	}
	// The channel doors keep a rule of their own in the licensed build, where
	// TestCommunicationMessagingFreshHTTP holds it. A tree without the channel services (the
	// Community export) answers every one of them with the edition refusal, which
	// TestCommunityMountsEveryChannelRouteAsTheEditionRefusal holds.
	//
	// The work-item doors and a session's peer sends keep their rules in the licensed build,
	// where the named tests hold them. A tree without the work-item services (the Community
	// export) answers every work-item route with the edition refusal, which
	// TestCommunityMountsEveryWorkItemRouteAsTheEditionRefusal holds, and sends nothing to a
	// peer: there a session's peers route keeps the owner gate of every route on one session,
	// which TestEveryRouteOnOneSessionRefusesAColleague holds, and the rule on each chosen peer,
	// which TestColleagueCannotChooseAnotherPersonsSessionAsAPeer holds in every build.
	doorTestFor := func(carries func(string) bool) func(string) string {
		channelDoorTest := "TestCommunicationMessagingFreshHTTP"
		if !carries(channelState) {
			channelDoorTest = "TestCommunityMountsEveryChannelRouteAsTheEditionRefusal"
		}
		workItemDoorTests := map[string]string{}
		if !carries(workService) {
			for _, name := range []string{"TestColleagueCannotPutWorkInAnotherPersonsSessionInbox", "TestSessionPeersAcrossAuthorizedFolders", "TestWorkSessionAttachmentsRespectBothPeopleAndPreserveOwnership"} {
				workItemDoorTests[name] = "TestCommunityMountsEveryWorkItemRouteAsTheEditionRefusal"
			}
			for _, name := range []string{
				"TestWhoseSessionAPeerSendReachesByEverySenderTargetBranchAndOversight",
				"TestASessionAnAdministratorResumedReachesItsLaunchersSessionsNotTheAdministrators",
				"TestAPeerLinkIsStoredOnlyWhenItsSendsDeliver",
			} {
				workItemDoorTests[name] = "TestEveryRouteOnOneSessionRefusesAColleague"
			}
		}
		return func(name string) string {
			if name == "TestCommunicationMessagingFreshHTTP" {
				name = channelDoorTest
			}
			if alt, ok := workItemDoorTests[name]; ok {
				name = alt
			}
			return name
		}
	}
	declaredBy := func(carries func(string) bool) func(string) bool {
		return func(name string) bool { return slices.ContainsFunc(declaredIn[name], carries) }
	}
	doorTest, declared := doorTestFor(carried), declaredBy(carried)
	exportDoorTest, exportDeclared := doorTestFor(exportCarries), declaredBy(exportCarries)
	skipped, predicted := 0, 0
	counts := map[doorClass]int{}
	for _, row := range sessionDoors {
		counts[row.class]++
		if !matched[row.op] {
			// A Community build holds neither evals (Engineer, R16) nor knowledge (Engineer, R11): their
			// rows have no operation there, and publishedSessionOperations refuses any such operation a
			// Community build publishes.
			if !evalsBuilt() && withheldDoorModule(row.op) {
				continue
			}
			// The licensed build's sessions module registers no sharing route (its overlay serves
			// them, Business): the Community build's refusals are the only ones here.
			if !sharingRefusedHere() && isSharingDoor(row.op) {
				continue
			}
			t.Errorf("the row %q matches no published operation: remove it or correct it", row.op)
		}
		if row.why == "" {
			t.Errorf("the row %q says no why", row.op)
		}
		switch row.class {
		case doorAsks, doorOwnRule:
			names := doorTestName.FindAllString(row.held, -1)
			if len(names) == 0 {
				t.Errorf("the row %q (%s) names no test", row.op, row.class)
			}
			for _, name := range names {
				if predictExport && !exportDeclared(exportDoorTest(name)) {
					predicted++
				}
				name = doorTest(name)
				if declared(name) {
					continue
				}
				// Only the exported tree skips a test whose file it does not carry, and says so.
				if exported {
					skipped++
					t.Logf("the row %q names %s, whose test file the exported tree does not carry", row.op, name)
					continue
				}
				t.Errorf("the row %q names %s, which no test file declares", row.op, name)
			}
		case doorDoesNotAsk:
			if row.held == "" {
				t.Errorf("the row %q does not ask the owner rule and names no follow-up", row.op)
			}
		case doorNoSession:
		default:
			t.Errorf("the row %q has no class", row.op)
		}
	}
	t.Logf("%d operations in %d rows: %d ask the owner rule, %d keep a rule of their own, %d do not ask, %d name no session",
		len(ops), len(sessionDoors), counts[doorAsks], counts[doorOwnRule], counts[doorDoesNotAsk], counts[doorNoSession])
	if exported {
		t.Logf("%d named test(s) are in files the exported tree does not carry", skipped)
		if skipped > exportedDoorTestSkips {
			t.Errorf("the exported tree skips %d named test(s); the manifest predicted at most %d (exportedDoorTestSkips)", skipped, exportedDoorTestSkips)
		}
	} else if predictExport && predicted != exportedDoorTestSkips {
		t.Errorf("the export will skip %d named test(s) whose files it withholds; exportedDoorTestSkips says %d: set it to %d", predicted, exportedDoorTestSkips, predicted)
	}
}
