// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import "encoding/json"

// The first line a session sends Claude Code registers the engine's hooks, and the start
// waits for its answer (modules/sessions/claude_tool_hooks.go). It is no turn. A program that
// stands in for Claude Code answers it with one of these, by the language it is written in.
const (
	// claudeStandInTurns is for Python: turns() is stdin without the registration, which it
	// answers. The program imports json and sys.
	claudeStandInTurns = `def turns():
    for line in sys.stdin:
        ask = json.loads(line)
        if ask.get('type') == 'control_request' and ask['request'].get('subtype') == 'initialize':
            print(json.dumps({'type':'control_response','response':{'subtype':'success','request_id':ask['request_id'],'response':{'commands':[],'agents':[]}}}), flush=True)
        else:
            yield line
`
	// claudeStandInConfirm is for sh: confirm answers its line when it is the registration.
	claudeStandInConfirm = `confirm() {
  case $1 in *'"subtype":"initialize"'*)
    id=${1#*'"request_id":"'}
    printf '{"type":"control_response","response":{"subtype":"success","request_id":"%s","response":{"commands":[],"agents":[]}}}\n' "${id%%'"'*}" ;;
  esac
}
`
)

// claudeConfirmation is for a stand-in inside the test's process: the answer to line when it is
// the registration, nil when it is not.
func claudeConfirmation(line []byte) []byte {
	var ask struct {
		ID      string `json:"request_id"`
		Request struct {
			Subtype string `json:"subtype"`
		} `json:"request"`
	}
	if json.Unmarshal(line, &ask) != nil || ask.Request.Subtype != "initialize" {
		return nil
	}
	return []byte(`{"type":"control_response","response":{"subtype":"success","request_id":"` + ask.ID + `","response":{"commands":[],"agents":[]}}}`)
}
