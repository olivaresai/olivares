// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api/oas"
	"github.com/olivaresai/olivares/core/api/oas/oastest"
)

// The session and folder operations whose handlers sit in Community files publish every
// success their handlers answer, each with the body the handler's Go type writes: a create
// answers 201, a launch or a handoff a person must approve 202, a removal without a body 204,
// and no body is the empty object.
//
// Not here: POST /workspaces/{ref}/terminals/{tid}/size writes the empty object itself, which
// is what it publishes; POST /workspaces/{ref}/wiki is answered from wiki.go, which is placed
// with Olivares AI Engineer.
func TestTheSessionAndFolderOperationsPublishTheirBodies(t *testing.T) {
	one := func(t reflect.Type) map[string][]reflect.Type { return map[string][]reflect.Type{"200": {t}} }
	created := func(t reflect.Type) map[string][]reflect.Type { return map[string][]reflect.Type{"201": {t}} }
	run := reflect.TypeFor[runDTO]()
	live := reflect.TypeFor[liveDTO]()
	binding := reflect.TypeFor[providerBindingDTO]()
	deleted := reflect.TypeFor[deletedDTO]()
	timeline := reflect.TypeFor[listResponse[timelineDTO]]()
	handoff := reflect.TypeFor[handoffResultDTO]()
	switched := reflect.TypeFor[switchRunResponse]()
	oastest.CheckOperations(t, (&Module{}).OperationDocumentation, []oastest.Operation{
		{Method: http.MethodPost, Pattern: "/runs", Bodies: map[string][]reflect.Type{"201": {run}, "202": {run}}},
		{Method: http.MethodDelete, Pattern: "/runs/{ref}", Bodies: one(deleted)},
		{Method: http.MethodPost, Pattern: "/runs/{ref}/cleanup", Bodies: one(run)},
		{Method: http.MethodPost, Pattern: "/runs/{ref}/move", Bodies: one(run)},
		{Method: http.MethodPost, Pattern: "/runs/{ref}/resume", Bodies: one(run)},
		{Method: http.MethodPost, Pattern: "/runs/{ref}/tasks/{task}/stop", Bodies: one(run)},
		{Method: http.MethodPut, Pattern: "/runs/{ref}/peers", Bodies: one(run)},
		{Method: http.MethodGet, Pattern: "/runs/{ref}/handoff", Bodies: one(reflect.TypeFor[handoffPreviewDTO]())},
		{Method: http.MethodPost, Pattern: "/runs/{ref}/handoff", Bodies: map[string][]reflect.Type{"201": {handoff}, "202": {handoff}}},
		{Method: http.MethodPost, Pattern: "/runs/{ref}/switch", Bodies: map[string][]reflect.Type{"200": {switched}, "202": {switched}}},
		{Method: http.MethodGet, Pattern: "/runs/{ref}/activity", Bodies: one(reflect.TypeFor[activityDTO]())},
		{Method: http.MethodGet, Pattern: "/runs/{ref}/activity/agents/{agent}", Bodies: one(reflect.TypeFor[activityAgentDTO]())},
		{Method: http.MethodGet, Pattern: "/runs/{ref}/activity/agents/{agent}/lines", Bodies: one(reflect.TypeFor[activityAgentLinesDTO]())},
		{Method: http.MethodGet, Pattern: "/runs/{ref}/activity/calls/{call}", Bodies: one(reflect.TypeFor[activityCallDTO]())},
		{Method: http.MethodPost, Pattern: "/engine-keys/{driver}/adopt", Bodies: created(reflect.TypeFor[providerAccountDTO]())},
		{Method: http.MethodPost, Pattern: "/engine-keys/{driver}/release", Bodies: one(reflect.TypeFor[providerAccountDTO]())},
		{Method: http.MethodPost, Pattern: "/provider-accounts/{ref}/sign-out", Bodies: one(reflect.TypeFor[providerAccountDTO]())},
		{Method: http.MethodGet, Pattern: "/runs/{ref}/messages", Bodies: one(reflect.TypeFor[messagesDTO]())},
		{Method: http.MethodGet, Pattern: "/runs/{ref}/events", Bodies: one(reflect.TypeFor[listResponse[runEventDTO]]())},
		{Method: http.MethodGet, Pattern: "/runs/{ref}/changes", Bodies: one(reflect.TypeFor[runChangesDTO]())},
		{Method: http.MethodGet, Pattern: "/runs/{ref}/changes/file", Bodies: one(reflect.TypeFor[runChangedFileDTO]())},
		{Method: http.MethodGet, Pattern: "/runs/{ref}/outputs", Bodies: one(reflect.TypeFor[runOutputsDTO]())},
		{Method: http.MethodGet, Pattern: "/runs/{ref}/diff", Bodies: one(reflect.TypeFor[runWorktreeDiffDTO]())},
		{Method: http.MethodGet, Pattern: "/runs/{ref}/diff/file", Bodies: one(reflect.TypeFor[runWorktreeDiffFileDTO]())},
		{Method: http.MethodGet, Pattern: "/live", Bodies: one(reflect.TypeFor[listResponse[liveDTO]]())},
		{Method: http.MethodGet, Pattern: "/live/{ref}", Bodies: one(live)},
		{Method: http.MethodGet, Pattern: "/live/by-id/{live_ref}", Bodies: one(live)},
		{Method: http.MethodGet, Pattern: "/live/{ref}/timeline", Bodies: one(timeline)},
		{Method: http.MethodGet, Pattern: "/live/by-id/{live_ref}/timeline", Bodies: one(timeline)},
		{Method: http.MethodPost, Pattern: "/forwarded-variables/mask", Bodies: one(reflect.TypeFor[ForwardedMaskReport]())},
		{Method: http.MethodPost, Pattern: "/tool-file-masks/give-up", Bodies: one(reflect.TypeFor[GiveUpReport]())},
		{Method: http.MethodGet, Pattern: "/source-items", Bodies: one(reflect.TypeFor[sourceItemDTO]())},
		{Method: http.MethodGet, Pattern: "/tools", Bodies: one(reflect.TypeFor[toolsDTO]())},
		{Method: http.MethodGet, Pattern: "/provider-source-bindings", Bodies: one(reflect.TypeFor[listResponse[providerBindingDTO]]())},
		{Method: http.MethodPost, Pattern: "/provider-source-bindings", Bodies: created(binding)},
		{Method: http.MethodGet, Pattern: "/provider-source-bindings/{ref}", Bodies: one(binding)},
		{Method: http.MethodPost, Pattern: "/provider-source-bindings/{ref}/revoke", Bodies: one(binding)},
		{Method: http.MethodPost, Pattern: "/workspaces", Bodies: created(reflect.TypeFor[workspaceDTO]())},
		{Method: http.MethodPatch, Pattern: "/workspaces/{ref}", Bodies: one(reflect.TypeFor[workspaceDTO]())},
		{Method: http.MethodDelete, Pattern: "/workspaces/{ref}", Bodies: one(deleted)},
		{Method: http.MethodGet, Pattern: "/workspaces/{ref}/files", Bodies: one(reflect.TypeFor[fileListResponse]())},
		{Method: http.MethodGet, Pattern: "/workspaces/{ref}/files/stat", Bodies: one(reflect.TypeFor[fileEntry]())},
		{Method: http.MethodGet, Pattern: "/workspaces/{ref}/files/raw", Bodies: one(reflect.TypeFor[fileReadResponse]())},
		{Method: http.MethodPut, Pattern: "/workspaces/{ref}/files/raw", Bodies: one(reflect.TypeFor[writeResponse]())},
		{Method: http.MethodPost, Pattern: "/workspaces/{ref}/files/dir", Bodies: created(reflect.TypeFor[fileEntry]())},
		{Method: http.MethodPost, Pattern: "/workspaces/{ref}/files/move", Bodies: one(reflect.TypeFor[movedDTO]())},
		{Method: http.MethodDelete, Pattern: "/workspaces/{ref}/files", Bodies: one(deleted)},
		{Method: http.MethodGet, Pattern: "/workspaces/{ref}/backups", Bodies: one(reflect.TypeFor[folderBackupListDTO]())},
		{Method: http.MethodPost, Pattern: "/workspaces/{ref}/restore", Bodies: created(reflect.TypeFor[folderRestoreDTO]())},
		{Method: http.MethodGet, Pattern: "/quick-commands", Bodies: one(reflect.TypeFor[quickCommandListDTO]())},
		{Method: http.MethodPost, Pattern: "/quick-commands", Bodies: created(reflect.TypeFor[quickCommandDTO]())},
		{Method: http.MethodPatch, Pattern: "/quick-commands/{id}", Bodies: one(reflect.TypeFor[quickCommandDTO]())},
		{Method: http.MethodDelete, Pattern: "/quick-commands/{id}", Bodies: map[string][]reflect.Type{"204": nil}},
		{Method: http.MethodGet, Pattern: "/workspaces/{ref}/quick-commands", Bodies: one(reflect.TypeFor[quickCommandListDTO]())},
		{Method: http.MethodPost, Pattern: "/workspaces/{ref}/quick-commands", Bodies: created(reflect.TypeFor[quickCommandDTO]())},
		{Method: http.MethodPatch, Pattern: "/workspaces/{ref}/quick-commands/{id}", Bodies: one(reflect.TypeFor[quickCommandDTO]())},
		{Method: http.MethodDelete, Pattern: "/workspaces/{ref}/quick-commands/{id}", Bodies: map[string][]reflect.Type{"204": nil}},
		{Method: http.MethodGet, Pattern: "/workspaces/{ref}/terminals", Bodies: one(reflect.TypeFor[terminalListDTO]())},
		{Method: http.MethodPost, Pattern: "/workspaces/{ref}/terminals", Bodies: created(reflect.TypeFor[terminalStartedDTO]())},
		{Method: http.MethodDelete, Pattern: "/workspaces/{ref}/terminals/{tid}", Bodies: one(reflect.TypeFor[terminalClosedDTO]())},
		{Method: http.MethodPost, Pattern: "/workspaces/{ref}/terminals/{tid}/input", Bodies: one(reflect.TypeFor[terminalInputDTO]())},
		{Method: http.MethodGet, Pattern: "/workspaces/{ref}/sftp", Bodies: one(reflect.TypeFor[sftpStatusDTO]())},
		{Method: http.MethodPost, Pattern: "/workspaces/{ref}/sftp", Bodies: created(reflect.TypeFor[sftpCredentialDTO]())},
		{Method: http.MethodDelete, Pattern: "/push/subscriptions/{id}", Bodies: map[string][]reflect.Type{"204": nil}},
	})
}

// Deleting a session keeps publishing the legal hold's answers beside its body: 423 while
// the records are held, 503 while the hold cannot be checked.
func TestDeletingASessionKeepsItsLegalHoldAnswers(t *testing.T) {
	doc, _ := (&Module{}).OperationDocumentation(http.MethodDelete, "/runs/{ref}")
	for _, status := range []string{"423", "503"} {
		if _, ok := doc.Responses[status]; !ok {
			t.Errorf("DELETE /runs/{ref} no longer publishes %s", status)
		}
	}
}

// A handoff, its preview and a stored conversation can wait for the server that leads and for the
// tool's home: the document says so, and to try again.
func TestReadingOrHandingOverAConversationPublishesThatItMayHaveToWait(t *testing.T) {
	for _, o := range []struct{ method, pattern string }{
		{http.MethodGet, "/runs/{ref}/handoff"},
		{http.MethodPost, "/runs/{ref}/handoff"},
		{http.MethodGet, "/runs/{ref}/messages"},
	} {
		doc, _ := (&Module{}).OperationDocumentation(o.method, o.pattern)
		answer, _ := doc.Responses["503"].(map[string]any)
		if text, _ := answer["description"].(string); !strings.Contains(text, "does not lead") || !strings.Contains(text, "Retry-After") {
			t.Errorf("%s %s publishes 503 as %q", o.method, o.pattern, text)
		}
	}
}

// Rewriting a session template publishes the legal hold's refusal and keeps its request body.
func TestRewritingATemplatePublishesTheLegalHoldAnswer(t *testing.T) {
	doc, ok := (&Module{}).OperationDocumentation(http.MethodPut, "/templates/{id}")
	if _, held := doc.Responses["423"]; !ok || !held || doc.RequestBody == nil {
		t.Errorf("PUT /templates/{id} publishes %v, want 423 beside its answers and its request body", doc.Responses)
	}
}

func TestTerminalListEncodesAnEmptyArrayAndPublishesItsRows(t *testing.T) {
	raw, err := json.Marshal(terminalListDTO{})
	if err != nil || string(raw) != `{"items":[]}` {
		t.Fatalf("empty terminal list = %s (%v), want an empty items array", raw, err)
	}

	doc, _ := (&Module{}).OperationDocumentation(http.MethodGet, "/workspaces/{ref}/terminals")
	body := oastest.Body(doc, "200")
	properties, _ := body["properties"].(map[string]any)
	items, _ := properties["items"].(map[string]any)
	if items["type"] != "array" {
		t.Fatalf("published terminal items type = %v, want array", items["type"])
	}
	if want := oas.SchemaFor[terminalRowDTO](); !reflect.DeepEqual(items["items"], want) {
		t.Errorf("published terminal row = %v, want %v", items["items"], want)
	}
}
