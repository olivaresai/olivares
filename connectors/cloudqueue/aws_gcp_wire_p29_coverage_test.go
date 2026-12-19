// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package cloudqueue

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p29Sink struct {
	edges    []model.EdgeObservation
	findings []model.FindingReport
}

func (p *p29Sink) Emit(_ context.Context, obs model.Observation) error {
	switch v := obs.(type) {
	case model.EdgeObservation:
		p.edges = append(p.edges, v)
	case model.FindingReport:
		p.findings = append(p.findings, v)
	}
	return nil
}

func TestAWSWireDecodeErrorsAndBestEffortSubsP29(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Amz-Target") == eventBridgeListBuses {
			w.Header().Set("Content-Type", eventBridgeContentType)
			// Bus with empty ARN falls back to Name; blank bus skipped.
			_, _ = io.WriteString(w, `{"EventBuses":[{"Name":"fallback-bus","Arn":""},{"Name":"","Arn":""},{"Name":"default","Arn":"arn:aws:events:us-east-1:111122223333:event-bus/default"}]}`)
			return
		}
		_ = r.ParseForm()
		switch r.Form.Get("Action") {
		case "ListQueues":
			// Invalid XML triggers a health finding for SQS without aborting SNS/EventBridge.
			w.Header().Set("Content-Type", "text/xml")
			_, _ = io.WriteString(w, `<ListQueuesResponse><broken`)
		case "ListTopics":
			w.Header().Set("Content-Type", "text/xml")
			_, _ = io.WriteString(w, `<ListTopicsResponse><ListTopicsResult><Topics>
				<member><TopicArn>arn:aws:sns:us-east-1:111122223333:alerts</TopicArn></member>
			</Topics></ListTopicsResult></ListTopicsResponse>`)
		case "ListSubscriptionsByTopic":
			// Best-effort fan-out failure must NOT produce an SNS health finding.
			http.Error(w, "access denied", http.StatusForbidden)
		default:
			http.Error(w, "unexpected action", http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	t.Setenv(envAccessKeyID, "")
	t.Setenv(envSecretAccessKey, "")
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgProvider:        providerAWS,
		cfgAccountID:       "111122223333",
		cfgAccessKeyID:     "AKIAEXAMPLE",
		cfgSecretAccessKey: "secret-p29",
		cfgSQSEndpoint:     srv.URL,
		cfgSNSEndpoint:     srv.URL,
		cfgEvBridgeEndpt:   srv.URL,
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close(context.Background()) }()

	sink := &p29Sink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}

	// Exactly 1 health finding (SQS XML decode error); SNS fan-out error is best-effort.
	if len(sink.findings) != 1 || sink.findings[0].SubjectKind != subjectSQS {
		t.Fatalf("findings = %+v, want 1 SQS health finding", sink.findings)
	}
	// Edges: 1 SNS topic + 2 EventBridge buses (ARN + Name fallback) = 3 edges.
	if len(sink.edges) != 3 {
		t.Fatalf("got %d edges, want 3: %+v", len(sink.edges), sink.edges)
	}
}

func TestGCPPaginationAndDecodeErrorsP29(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-p29" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		pt := r.URL.Query().Get("pageToken")
		switch {
		case strings.HasSuffix(r.URL.Path, "/topics"):
			w.Header().Set("Content-Type", "application/json")
			if pt == "" {
				_, _ = io.WriteString(w, `{"topics":[{"name":"projects/p29/topics/b"},{"name":" "}],"nextPageToken":"t-page-2"}`)
			} else {
				_, _ = io.WriteString(w, `{"topics":[{"name":"projects/p29/topics/a"}]}`)
			}
		case strings.HasSuffix(r.URL.Path, "/subscriptions"):
			w.Header().Set("Content-Type", "application/json")
			if pt == "" {
				_, _ = io.WriteString(w, `{"subscriptions":[
					{"name":"projects/p29/subscriptions/s2","topic":"projects/p29/topics/b"},
					{"name":"projects/p29/subscriptions/orphan","topic":"_deleted-topic_"}
				],"nextPageToken":"s-page-2"}`)
			} else {
				_, _ = io.WriteString(w, `{"subscriptions":[
					{"name":"projects/p29/subscriptions/s1","topic":"projects/p29/topics/a"}
				]}`)
			}
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer srv.Close()

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgProvider:       providerGCP,
		cfgProject:        "p29",
		cfgAccessToken:    "tok-p29",
		cfgPubSubEndpoint: srv.URL,
	}}); err != nil {
		t.Fatalf("Open(gcp): %v", err)
	}
	defer func() { _ = s.Close(context.Background()) }()

	sink := &p29Sink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather(gcp): %v", err)
	}
	if len(sink.findings) != 0 {
		t.Fatalf("unexpected findings: %+v", sink.findings)
	}
	// 2 paginated topics + 2 paginated subscriptions (orphan skipped) = 4 edges.
	if len(sink.edges) != 4 {
		t.Fatalf("got %d edges, want 4: %+v", len(sink.edges), sink.edges)
	}
	// Sorted deterministic order: topic a before topic b.
	if sink.edges[0].ResourceRef != "projects/p29/topics/a" || sink.edges[1].ResourceRef != "projects/p29/topics/b" {
		t.Fatalf("topics not sorted: %q, %q", sink.edges[0].ResourceRef, sink.edges[1].ResourceRef)
	}
}

func TestOutputNotifyErrorsAndUnopenedGuardP29(t *testing.T) {
	// Unopened Output returns error.
	unopened := NewOutput()
	if desc := unopened.Descriptor(); desc.Name != OutputName || desc.Type != sdk.TypeOutput {
		t.Fatalf("unexpected Output Descriptor: %+v", desc)
	}
	if err := unopened.Notify(context.Background(), sdk.Notification{Title: "x"}); err == nil || !strings.Contains(err.Error(), "not open") {
		t.Fatalf("Notify(unopened) = %v, want not open error", err)
	}
	if unopened.httpClient() == nil {
		t.Fatal("unopened.httpClient() returned nil")
	}
	if err := unopened.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Non-200 from SNS Publish and Pub/Sub Publish both return status errors.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ":publish") {
			var body pubsubPublishRequest
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Messages) != 1 {
				http.Error(w, "bad body", http.StatusBadRequest)
				return
			}
			if _, err := base64.StdEncoding.DecodeString(body.Messages[0].Data); err != nil {
				http.Error(w, "bad base64", http.StatusBadRequest)
				return
			}
			http.Error(w, "pubsub throttled", http.StatusTooManyRequests)
			return
		}
		http.Error(w, "sns throttled", http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	notif := sdk.Notification{
		Type:     "finding.reported",
		Title:    "p29 test",
		Body:     "body",
		Severity: model.SeverityMedium,
		Tenant:   "acme",
		Time:     time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC),
	}

	t.Setenv(envAccessKeyID, "")
	t.Setenv(envSecretAccessKey, "")
	oAWS := NewOutput()
	if err := oAWS.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgProvider:        providerAWS,
		cfgSNSEndpoint:     srv.URL,
		cfgAccessKeyID:     "AKIAEXAMPLE",
		cfgSecretAccessKey: "secret-p29",
		cfgEgressTarget:    "arn:aws:sns:us-east-1:111122223333:out",
	}}); err != nil {
		t.Fatalf("Open(aws output): %v", err)
	}
	if err := oAWS.Notify(context.Background(), notif); err == nil || !strings.Contains(err.Error(), "status 503") {
		t.Fatalf("Notify(aws 503) = %v, want status 503", err)
	}

	oGCP := NewOutput()
	if err := oGCP.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgProvider:       providerGCP,
		cfgProject:        "p29",
		cfgAccessToken:    "tok-p29",
		cfgPubSubEndpoint: srv.URL,
		cfgEgressTarget:   "out-topic",
	}}); err != nil {
		t.Fatalf("Open(gcp output): %v", err)
	}
	if err := oGCP.Notify(context.Background(), notif); err == nil || !strings.Contains(err.Error(), "status 429") {
		t.Fatalf("Notify(gcp 429) = %v, want status 429", err)
	}
}

func TestPubSubURLAndNewEventIDP29(t *testing.T) {
	s := New()
	s.cfg.pubsubEndpoint = "https://pubsub.googleapis.com/"
	if got := s.pubsubURL("/v1/projects/p/topics", ""); got != "https://pubsub.googleapis.com/v1/projects/p/topics" {
		t.Errorf("pubsubURL(no token) = %q", got)
	}
	if got := s.pubsubURL("/v1/projects/p/topics", "tok2"); got != "https://pubsub.googleapis.com/v1/projects/p/topics?pageToken=tok2" {
		t.Errorf("pubsubURL(with token) = %q", got)
	}
	if s.httpClient() == nil {
		t.Error("Source.httpClient() returned nil")
	}

	id1, err := newEventID()
	if err != nil || len(id1) != 32 {
		t.Fatalf("newEventID() = (%q, %v), want 32-char hex", id1, err)
	}
	id2, err := newEventID()
	if err != nil || id1 == id2 {
		t.Fatalf("newEventID() produced duplicate or error: %q vs %q, err=%v", id1, id2, err)
	}
}
