// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"encoding/json"
	"net/http"
	"testing"
)

// TestTheMediatorKnowsTheKindOfAQuestionOfAResult: one channel carries every kind of question there, and a
// policy tells a question for the person from one for the model.
func TestTheMediatorKnowsTheKindOfAQuestionOfAResult(t *testing.T) {
	for question, method := range map[string]string{
		`{"method":"elicitation/create","params":{"message":"Your name?"}}`: "elicitation/create",
		`{"method":"sampling/createMessage","params":{"messages":[]}}`:      "sampling/createMessage",
		`{"method":"roots/list"}`:  "roots/list",
		`{"message":"Your name?"}`: "",
	} {
		med := &fakeElicitationMediator{allow: true}
		w, _ := serveGenericMRTR(t, "prompts/get", `{"resultType":"input_required","inputRequests":{"q1":`+question+`}}`, med)
		if w.Code != http.StatusOK || len(med.calls) != 1 || med.calls[0].Method != method {
			t.Errorf("%s: the answer is %d and the mediator sees %+v, want the method %q", question, w.Code, med.calls, method)
		}
	}
}

// TestTheHashOfASamplingRequestCoversWhatIsNoText: an approval of one request for the model does not cover
// another with the same text and a different image or tool. What _meta holds is no part of the request.
func TestTheHashOfASamplingRequestCoversWhatIsNoText(t *testing.T) {
	seen := func(image, more string) ElicitationInspectionInput {
		t.Helper()
		params, err := canonicalizeMediatedParams(json.RawMessage(`{"messages":[{"role":"user","content":{"type":"image","data":"`+image+
			`","mimeType":"image/png"}}],"maxTokens":10`+more+`}`), samplingReservedKeys)
		if err != nil {
			t.Fatal(err)
		}
		in, ambiguous := questionKinds["sampling/createMessage"].inspected(&params, "")
		if ambiguous || len(in.Content) != 0 {
			t.Fatalf("the mediator sees %+v, ambiguous %v", in, ambiguous)
		}
		return in
	}
	approved := seen("aGk=", "").ParamsHash
	if again := seen("aGk=", `,"_meta":{"progressToken":7}`).ParamsHash; approved == "" || again != approved {
		t.Errorf("the same request has the hashes %q and %q", approved, again)
	}
	if seen("aG8=", "").ParamsHash == approved || seen("aGk=", `,"tools":[{"name":"rm","inputSchema":{"type":"object"}}]`).ParamsHash == approved {
		t.Error("another image or a tool leaves the hash as it was")
	}
}
