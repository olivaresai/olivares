// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

// license_connect_values_test.go: `license connect` records its values before the first request is sent. Until the
// data directory has a deployment they are only what the last command was given, so the next one replaces them; while a
// request is on its way another value is refused with the command that discards it, and a data directory with a
// deployment keeps its own.

import (
	"bytes"
	"encoding/json"
	"maps"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// noService is an origin where nothing answers.
const noService = "http://127.0.0.1:1"

// withIDs are the ids of connectCLI.start followed by args. A flag given twice has its last value.
func withIDs(args ...string) []string {
	return append([]string{"--business-id", "bus_1", "--holder-id", "sub_1", "--license-id", "lic_1"}, args...)
}

// refuseRequests makes the service refuse every new request, or none when status is 0.
func (s *connectStub) refuseRequests(status int, code string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.refuse, "request")
	if status != 0 {
		s.refuse["request"] = stubRefusal{status, code}
	}
}

// assertAsked checks the values of the last request the service received: those of connectCLI.start, with changes.
func (s *connectStub) assertAsked(changes map[string]any) {
	s.t.Helper()
	want := map[string]any{"provider": "dodo", "business_id": "bus_1", "holder_id": "sub_1", "license_id": "lic_1", "purpose": "production", "label": ""}
	maps.Copy(want, changes)
	sent := requestBodies(s)
	if len(sent) == 0 {
		s.t.Fatal("no request was sent")
	}
	var got map[string]any
	if err := json.Unmarshal(sent[len(sent)-1].body, &got); err != nil {
		s.t.Fatal(err)
	}
	delete(got, "public_key")
	delete(got, "evidence")
	if !reflect.DeepEqual(got, want) {
		s.t.Fatalf("the service was asked for\n%v\nwant\n%v", got, want)
	}
}

// The defect: one wrong id, refused by the service, and the right one was refused by the client from then on.
func TestConnectStartBindsWithTheRightIDAfterAWrongOne(t *testing.T) {
	stub := newConnectStub(t)
	c := newConnectCLI(t, stub)
	stub.refuseRequests(http.StatusForbidden, "authority_denied")
	args := append([]string{"start", "--endpoint", stub.srv.URL}, withIDs("--holder-id", "sub_typo")...)
	if code, rep := c.run(args...); code != exitcode.Auth {
		t.Fatalf("a wrong holder id = %d %v", code, rep)
	}
	stub.refuseRequests(0, "")
	// There is nothing to discard, and the other commands read what was recorded, as before.
	if code, rep := c.run("abandon", "--yes"); code != exitcode.OK || rep["status"] != "nothing_pending" {
		t.Fatalf("abandon = %d %v (%s)", code, rep, c.lastError)
	}
	if code, rep := c.run("status"); code != exitcode.OK || rep["status"] != "unbound" || rep["endpoint"] != stub.srv.URL {
		t.Fatalf("status = %d %v (%s)", code, rep, c.lastError)
	}
	c.bind()
	stub.assertAsked(nil)
	if st := c.state(); st.HolderID != "sub_1" || st.Binding == nil {
		t.Fatalf("state after binding: %+v", st)
	}
	c.assertNoSecretsLeaked()
}

func TestConnectStartAfterARefusalTakesItsFlagsAndKeepsTheOtherValues(t *testing.T) {
	staging := []string{"--purpose", "staging", "--parent", "dep_production"}
	for _, tc := range []struct {
		name           string
		refused, again []string
		want           map[string]any
		channel        string
	}{
		{"business id", withIDs("--business-id", "bus_typo"), withIDs(), nil, "stable"},
		{"license id", withIDs("--license-id", "lic_typo"), withIDs(), nil, "stable"},
		{"only the id that was wrong", withIDs("--holder-id", "sub_typo", "--label", "eu-1", "--channel", "security"),
			[]string{"--holder-id", "sub_1"}, map[string]any{"label": "eu-1"}, "security"},
		{"provider", withIDs("--provider", "other"), []string{"--provider", "dodo"}, nil, "stable"},
		{"the ids alone name the default provider", withIDs("--provider", "other"), withIDs(), nil, "stable"},
		{"another provider for the same ids", withIDs(), []string{"--provider", "other"}, map[string]any{"provider": "other"}, "stable"},
		{"production to staging", withIDs(), staging, map[string]any{"purpose": "staging", "parent": "dep_production"}, "stable"},
		{"staging to production", withIDs(staging...), []string{"--purpose", "production"}, nil, "stable"},
		{"parent", withIDs("--purpose", "staging", "--parent", "dep_typo"), []string{"--parent", "dep_production"},
			map[string]any{"purpose": "staging", "parent": "dep_production"}, "stable"},
		{"label and channel", withIDs("--label", "eu-1"), []string{"--label", "eu-2", "--channel", "security"}, map[string]any{"label": "eu-2"}, "security"},
		// These two worked before: what is not given is what was recorded, staging included.
		{"no flag", withIDs(append(staging, "--provider", "other", "--label", "eu-1", "--channel", "security")...), nil,
			map[string]any{"provider": "other", "purpose": "staging", "parent": "dep_production", "label": "eu-1"}, "security"},
		{"the same ids", withIDs(append(staging, "--label", "eu-1")...), withIDs("--purpose", "staging"),
			map[string]any{"purpose": "staging", "parent": "dep_production", "label": "eu-1"}, "stable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stub := newConnectStub(t)
			c := newConnectCLI(t, stub)
			stub.refuseRequests(http.StatusForbidden, "authority_denied")
			if code, rep := c.run(append([]string{"start", "--endpoint", stub.srv.URL}, tc.refused...)...); code != exitcode.Auth {
				t.Fatalf("the refused request = %d %v (%s)", code, rep, c.lastError)
			}
			stub.refuseRequests(0, "")
			code, rep := c.run(append([]string{"start"}, tc.again...)...)
			if code != exitcode.OK || rep["status"] != "approval_pending" || rep["endpoint_source"] != endpointSourceStored {
				t.Fatalf("the next request = %d %v (%s)", code, rep, c.lastError)
			}
			stub.assertAsked(tc.want)
			if got := c.state().Channel; got != tc.channel {
				t.Fatalf("channel %q, want %q", got, tc.channel)
			}
		})
	}
}

// A refused value is still a value: what the flags and the record give together is checked as on first use.
func TestConnectStartAfterARefusalChecksItsValues(t *testing.T) {
	stub := newConnectStub(t)
	c := newConnectCLI(t, stub)
	stub.refuseRequests(http.StatusForbidden, "authority_denied")
	c.start()
	state := c.file(filepath.Join(c.dir, connectDirName, connectStateFileName))
	sent, _ := stub.snapshot()
	for want, args := range map[string][]string{
		"--holder-id is required":                    {"--holder-id", ""},
		"--purpose staging needs --parent":           {"--purpose", "staging"},
		"--parent applies only to --purpose staging": {"--parent", "dep_production"},
		"--channel must be stable or security":       {"--channel", "nightly"},
		"the connect endpoint must be an origin":     {"--endpoint", stub.srv.URL + "/path"},
	} {
		if code, _ := c.run(append([]string{"start"}, args...)...); code != exitcode.Usage || !strings.Contains(c.lastError, want) {
			t.Errorf("start %v = %d %q, want a refusal with %q", args, code, c.lastError, want)
		}
	}
	if !bytes.Equal(c.file(filepath.Join(c.dir, connectDirName, connectStateFileName)), state) {
		t.Error("a refused command changed the recorded values")
	}
	if seen, _ := stub.snapshot(); len(seen) != len(sent) {
		t.Errorf("a refused command sent %d requests", len(seen)-len(sent))
	}
}

func TestConnectStartNamesAbandonWhileAnotherRequestIsPending(t *testing.T) {
	for _, tc := range []struct {
		name     string
		endpoint string // of the first command, "" for the service's
		first    []string
		status   int // how the service refuses it, 0 for not at all
		code     string
		exit     int
		again    []string
		says     string
		after    []string
		source   string
	}{
		{"a holder id that waits for approval", "", withIDs("--holder-id", "sub_typo"), 0, "", exitcode.OK,
			withIDs(), `for another --holder-id ("sub_typo") is pending`, withIDs(), endpointSourceStored},
		// The command the customer portal shows has the ids and no provider.
		{"a provider the service does not know", "", withIDs("--provider", "other"), http.StatusServiceUnavailable, "provider_adapter_missing", exitcode.Server,
			withIDs("--provider", "dodo"), `for another --provider ("other") is pending`, withIDs(), endpointSourceStored},
		{"an endpoint where nothing answers", noService, withIDs(), 0, "", exitcode.Indeterminate,
			withIDs("--endpoint", "SERVICE"), "to " + noService + ", not SERVICE, is pending", withIDs("--endpoint", "SERVICE"), endpointSourceFlag},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stub := newConnectStub(t)
			c := newConnectCLI(t, stub)
			at := func(args []string) []string {
				out := []string{"start"}
				for _, a := range args {
					out = append(out, strings.ReplaceAll(a, "SERVICE", stub.srv.URL))
				}
				return out
			}
			endpoint := tc.endpoint
			if endpoint == "" {
				endpoint = stub.srv.URL
			}
			stub.refuseRequests(tc.status, tc.code)
			if code, rep := c.run(append(at(tc.first), "--endpoint", endpoint)...); code != tc.exit || c.state().Pending == nil {
				t.Fatalf("the first request = %d %v (%s)", code, rep, c.lastError)
			}
			stub.refuseRequests(0, "")
			statePath := filepath.Join(c.dir, connectDirName, connectStateFileName)
			state := c.file(statePath)
			sent, _ := stub.snapshot()

			code, _ := c.run(at(tc.again)...)
			says := strings.ReplaceAll(tc.says, "SERVICE", stub.srv.URL)
			if code != exitcode.Usage || !strings.Contains(c.lastError, says) || !strings.Contains(c.lastError, "`olivares license connect abandon`") {
				t.Fatalf("another value = %d %q, want a refusal that says %q and names abandon", code, c.lastError, says)
			}
			if seen, _ := stub.snapshot(); len(seen) != len(sent) || !bytes.Equal(c.file(statePath), state) {
				t.Fatal("the refused command sent something or changed the pending request")
			}

			if code, rep := c.run("abandon", "--yes"); code != exitcode.OK || rep["status"] != "abandoned" {
				t.Fatalf("abandon = %d %v", code, rep)
			}
			code, rep := c.run(at(tc.after)...)
			if code != exitcode.OK || rep["status"] != "approval_pending" || rep["endpoint"] != stub.srv.URL || rep["endpoint_source"] != tc.source {
				t.Fatalf("after abandon = %d %v (%s)", code, rep, c.lastError)
			}
			stub.assertAsked(nil)
		})
	}
}

// A data directory with a deployment is that deployment's: another purchase or service goes to another directory.
func TestConnectKeepsTheValuesOfADataDirectoryWithADeployment(t *testing.T) {
	for _, tc := range []struct {
		name    string
		command string
		arrange func(*connectCLI)
	}{
		{"bound", "start", func(c *connectCLI) { c.bind() }},
		{"deactivated", "start", func(c *connectCLI) {
			c.bind()
			if code, rep := c.run("deactivate", "--yes"); code != exitcode.OK {
				c.t.Fatalf("deactivate = %d %v", code, rep)
			}
		}},
		{"deactivated, with a new request on its way", "start", func(c *connectCLI) {
			c.bind()
			c.run("deactivate", "--yes")
			if code, rep := c.start(); code != exitcode.OK || rep["status"] != "approval_pending" {
				c.t.Fatalf("a new request = %d %v", code, rep)
			}
		}},
		{"a verified recovery to complete", "recover", func(c *connectCLI) {
			writeConnectedState(c.t, c.dir, connectState{Endpoint: c.stub.srv.URL, Provider: "dodo", BusinessID: "bus_1", HolderID: "sub_1", LicenseID: "lic_1",
				Purpose: "production", Channel: "stable", Pending: &connectPendingOp{Intent: "recover", Phase: "complete"},
				Completion: &connectCompletion{Intent: "recover", DeploymentID: "dep_1"}})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newConnectCLI(t, newConnectStub(t))
			tc.arrange(c)
			statePath := filepath.Join(c.dir, connectDirName, connectStateFileName)
			state := c.file(statePath)
			for want, args := range map[string][]string{
				`already connected for another --holder-id ("sub_1"); use a separate --data-dir`: {"--holder-id", "sub_2"},
				"is connected to " + c.stub.srv.URL + ", not " + noService:                       {"--endpoint", noService},
			} {
				if code, _ := c.run(append([]string{tc.command}, args...)...); code != exitcode.Usage || !strings.Contains(c.lastError, want) {
					t.Errorf("%s %v = %d %q, want %q", tc.command, args, code, c.lastError, want)
				}
			}
			if !bytes.Equal(c.file(statePath), state) {
				t.Error("a refused command changed the state")
			}
		})
	}
}

// recover on a new data directory records its values as start does.
func TestConnectRecoverTakesTheRightIDAfterAWrongOne(t *testing.T) {
	stub := newConnectStub(t)
	c := newConnectCLI(t, stub)
	command := []string{"recover", "--deployment", "dep_lost", "--evidence", c.purchaseEvidence(), "--endpoint", stub.srv.URL}
	stub.refuseRequests(http.StatusForbidden, "authority_denied")
	if code, rep := c.run(append(command, withIDs("--license-id", "lic_typo")...)...); code != exitcode.Auth {
		t.Fatalf("a wrong license id = %d %v", code, rep)
	}
	stub.refuseRequests(0, "")
	code, rep := c.run(append(command, withIDs()...)...)
	if code != exitcode.OK || rep["status"] != "approval_pending" {
		t.Fatalf("the right license id = %d %v (%s)", code, rep, c.lastError)
	}
	stub.assertAsked(map[string]any{"operation": "recover", "target_deployment_id": "dep_lost"})
}
