// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package ssf

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/sdk/model"
)

// scriptedSink keeps the kinds of the findings it accepts. refuse, when set, decides
// each one first.
type scriptedSink struct {
	refuse func(model.FindingReport) error
	mu     sync.Mutex
	got    []string
}

func (s *scriptedSink) Emit(_ context.Context, o model.Observation) error {
	f, ok := o.(model.FindingReport)
	if !ok {
		return nil
	}
	if s.refuse != nil {
		if err := s.refuse(f); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.got = append(s.got, f.Kind)
	return nil
}

func (s *scriptedSink) kinds() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Sorted(slices.Values(s.got))
}

func deliver(h http.HandlerFunc, token string) int {
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodPost, defaultPath, strings.NewReader(token)))
	return rec.Code
}

// A revocation whose delivery failed was refused as a replay when the transmitter
// sent it again, so it was never applied.
func TestFailedDeliveryIsAcceptedOnRetry(t *testing.T) {
	signJWK, jwks := testKeys(t)
	s := newReceiver(t, jwks, testReceiver, testIssuer)
	defer func() { _ = s.Close(context.Background()) }()
	tx := Transmitter{Issuer: testIssuer, Audience: testReceiver, Key: signJWK}
	token, err := tx.RevokeSession(subjectID{Format: "opaque", ID: testAgentSub}, fixedNow(), "jti-retry")
	if err != nil {
		t.Fatal(err)
	}

	down := true
	sink := &scriptedSink{refuse: func(model.FindingReport) error {
		if down {
			return errors.New("down")
		}
		return nil
	}}
	h := s.handle(context.Background(), sink)
	for range 2 {
		if code := deliver(h, token); code != http.StatusServiceUnavailable {
			t.Fatalf("failed delivery = %d, want 503", code)
		}
	}
	down = false
	if code := deliver(h, token); code != http.StatusAccepted {
		t.Fatalf("retry after a failed delivery = %d, want 202", code)
	}
	if code := deliver(h, token); code != http.StatusBadRequest {
		t.Fatalf("replay of a delivered SET = %d, want 400", code)
	}
	if got := sink.kinds(); !slices.Equal(got, []string{"caep_session_revoked"}) {
		t.Fatalf("delivered %v, want one caep_session_revoked", got)
	}
}

// A delivery that panics also gives the SET back.
func TestPanickedDeliveryIsAcceptedOnRetry(t *testing.T) {
	signJWK, jwks := testKeys(t)
	s := newReceiver(t, jwks, testReceiver, testIssuer)
	defer func() { _ = s.Close(context.Background()) }()
	tx := Transmitter{Issuer: testIssuer, Audience: testReceiver, Key: signJWK}
	token, err := tx.RevokeSession(subjectID{Format: "opaque", ID: testAgentSub}, fixedNow(), "jti-panic")
	if err != nil {
		t.Fatal(err)
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the sink's panic was swallowed")
			}
		}()
		deliver(s.handle(context.Background(), &scriptedSink{refuse: func(model.FindingReport) error { panic("sink") }}), token)
	}()
	if code := deliver(s.handle(context.Background(), &scriptedSink{}), token); code != http.StatusAccepted {
		t.Fatalf("retry after a panic = %d, want 202", code)
	}
}

// Two copies at the same moment give one delivery, and the second is told to come
// back instead of being refused for good.
func TestConcurrentCopiesDeliverOnce(t *testing.T) {
	signJWK, jwks := testKeys(t)
	s := newReceiver(t, jwks, testReceiver, testIssuer)
	defer func() { _ = s.Close(context.Background()) }()
	tx := Transmitter{Issuer: testIssuer, Audience: testReceiver, Key: signJWK}
	token, err := tx.RevokeSession(subjectID{Format: "opaque", ID: testAgentSub}, fixedNow(), "jti-twice")
	if err != nil {
		t.Fatal(err)
	}

	started, release := make(chan struct{}), make(chan struct{})
	sink := &scriptedSink{refuse: func(model.FindingReport) error {
		close(started)
		<-release
		return nil
	}}
	h := s.handle(context.Background(), sink)
	first := make(chan int, 1)
	go func() { first <- deliver(h, token) }()
	<-started
	if code := deliver(h, token); code != http.StatusServiceUnavailable {
		t.Errorf("copy during the delivery = %d, want 503", code)
	}
	close(release)
	if code := <-first; code != http.StatusAccepted {
		t.Errorf("first copy = %d, want 202", code)
	}
	if code := deliver(h, token); code != http.StatusBadRequest {
		t.Errorf("copy after the delivery = %d, want 400", code)
	}
	if got := sink.kinds(); len(got) != 1 {
		t.Errorf("delivered %v, want one finding", got)
	}
}

// When one event of a SET is delivered and another is not, the retry sends only the
// missing one.
func TestRetrySendsOnlyTheMissingEvent(t *testing.T) {
	signJWK, jwks := testKeys(t)
	s := newReceiver(t, jwks, testReceiver, testIssuer)
	defer func() { _ = s.Close(context.Background()) }()
	subject := `{"subject":{"format":"opaque","id":"` + testAgentSub + `"}`
	token := signSET(t, signJWK, setToken{
		Iss: testIssuer, Aud: audience{testReceiver}, Iat: fixedUnixTime, Jti: "jti-two-events",
		Events: map[string]json.RawMessage{
			evtSessionRevoked:   json.RawMessage(subject + `}`),
			evtCredentialChange: json.RawMessage(subject + `,"change_type":"revoke"}`),
		},
	})

	down := true
	sink := &scriptedSink{refuse: func(f model.FindingReport) error {
		if down && f.Kind == "caep_credential_revoked" {
			return errors.New("down")
		}
		return nil
	}}
	h := s.handle(context.Background(), sink)
	if code := deliver(h, token); code != http.StatusServiceUnavailable {
		t.Fatalf("partly failed delivery = %d, want 503", code)
	}
	down = false
	if code := deliver(h, token); code != http.StatusAccepted {
		t.Fatalf("retry = %d, want 202", code)
	}
	if code := deliver(h, token); code != http.StatusBadRequest {
		t.Fatalf("replay = %d, want 400", code)
	}
	if got := sink.kinds(); !slices.Equal(got, []string{"caep_credential_revoked", "caep_session_revoked"}) {
		t.Fatalf("delivered %v, want each finding once", got)
	}
}
