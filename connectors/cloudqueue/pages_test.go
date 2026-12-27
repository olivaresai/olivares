// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package cloudqueue

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

// pagedAWS hands every list out in two pages, as AWS does: SQS returns a NextToken
// only when MaxResults is set. With loop, the second page names itself as the next.
func pagedAWS(loop bool) http.Handler {
	page := func(token, a, b string) (item, next string) {
		switch {
		case token == "":
			return a, "p+/=2"
		case loop:
			return b, token
		default:
			return b, ""
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Amz-Target") == eventBridgeListBuses {
			raw, _ := io.ReadAll(r.Body)
			token := ""
			if strings.Contains(string(raw), `"NextToken":"p+/=2"`) {
				token = "p+/=2"
			}
			item, next := page(token, "bus-1", "bus-2")
			fmt.Fprintf(w, `{"EventBuses":[{"Arn":%q}],"NextToken":%q}`, item, next)
			return
		}
		_ = r.ParseForm()
		token := r.Form.Get("NextToken")
		switch r.Form.Get("Action") {
		case "ListQueues":
			item, next := page(token, "https://q/1", "https://q/2")
			if r.Form.Get("MaxResults") == "" {
				next = ""
			}
			fmt.Fprintf(w, `<ListQueuesResponse><ListQueuesResult><QueueUrl>%s</QueueUrl><NextToken>%s</NextToken></ListQueuesResult></ListQueuesResponse>`, item, next)
		case "ListTopics":
			item, next := page(token, "topic-1", "topic-2")
			fmt.Fprintf(w, `<ListTopicsResponse><ListTopicsResult><Topics><member><TopicArn>%s</TopicArn></member></Topics><NextToken>%s</NextToken></ListTopicsResult></ListTopicsResponse>`, item, next)
		case "ListSubscriptionsByTopic":
			item, next := page(token, "sub-1", "sub-2")
			fmt.Fprintf(w, `<ListSubscriptionsByTopicResponse><ListSubscriptionsByTopicResult><Subscriptions><member><SubscriptionArn>%s:%s</SubscriptionArn></member></Subscriptions><NextToken>%s</NextToken></ListSubscriptionsByTopicResult></ListSubscriptionsByTopicResponse>`, r.Form.Get("TopicArn"), item, next)
		}
	})
}

func TestGatherAWSReadsEveryPage(t *testing.T) {
	srv := httptest.NewServer(pagedAWS(false))
	defer srv.Close()
	sink := &fakeSink{}
	if err := openAWSSource(t, srv.URL, nil).Gather(context.Background(), sink); err != nil {
		t.Fatal(err)
	}
	if f := sink.findings(); len(f) != 0 {
		t.Fatalf("findings = %+v, want none", f)
	}
	got := map[string]bool{}
	for _, e := range sink.edges() {
		got[e.ResourceRef] = true
	}
	for _, want := range []string{
		"https://q/1", "https://q/2", "topic-1", "topic-2", "bus-1", "bus-2",
		"topic-1:sub-1", "topic-1:sub-2", "topic-2:sub-1", "topic-2:sub-2",
	} {
		if !got[want] {
			t.Errorf("%s was not read", want)
		}
	}
	if len(got) != 10 {
		t.Errorf("read %d resources, want 10: %v", len(got), got)
	}
}

// A list that never ends is reported, never taken for a whole one.
func TestGatherAWSSaysWhenAListDoesNotEnd(t *testing.T) {
	srv := httptest.NewServer(pagedAWS(true))
	defer srv.Close()
	sink := &fakeSink{}
	if err := openAWSSource(t, srv.URL, nil).Gather(context.Background(), sink); err != nil {
		t.Fatal(err)
	}
	kinds := map[string]bool{}
	for _, f := range sink.findings() {
		if f.Severity == model.SeverityMedium {
			kinds[f.SubjectKind] = true
		}
	}
	for _, k := range []string{subjectSQS, subjectSNS, subjectEventBridge} {
		if !kinds[k] {
			t.Errorf("no health finding for %s", k)
		}
	}
}

// Subscriptions that stop after their first page are reported once, and the topics after them
// are still read.
func TestGatherAWSSaysWhenSubscriptionsAreIncomplete(t *testing.T) {
	const second = "p+/=2"
	for name, later := range map[string]func(w http.ResponseWriter){
		"the second page is refused": func(w http.ResponseWriter) { http.Error(w, "Throttling", http.StatusBadRequest) },
		"the token comes back": func(w http.ResponseWriter) {
			_, _ = io.WriteString(w, `<ListSubscriptionsByTopicResponse><ListSubscriptionsByTopicResult><NextToken>`+second+`</NextToken></ListSubscriptionsByTopicResult></ListSubscriptionsByTopicResponse>`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			whole := pagedAWS(false)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				if q.Get("Action") == "ListSubscriptionsByTopic" && q.Get("NextToken") == second {
					later(w)
					return
				}
				whole.ServeHTTP(w, r)
			}))
			defer srv.Close()
			sink := &fakeSink{}
			if err := openAWSSource(t, srv.URL, nil).Gather(context.Background(), sink); err != nil {
				t.Fatal(err)
			}
			if f := sink.findings(); len(f) != 1 || f[0].SubjectKind != subjectSNS || !strings.Contains(f[0].Title, "subscriptions") {
				t.Errorf("findings = %+v, want one that says the SNS subscriptions are incomplete", f)
			}
			got := map[string]bool{}
			for _, e := range sink.edges() {
				got[e.ResourceRef] = true
			}
			for _, want := range []string{"topic-1", "topic-2", "topic-1:sub-1", "topic-2:sub-1", "bus-2"} {
				if !got[want] {
					t.Errorf("%s was not read", want)
				}
			}
		})
	}
}

func TestGatherGCPSaysWhenAListDoesNotEnd(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"nextPageToken":"again"}`)
	}))
	defer srv.Close()
	sink := &fakeSink{}
	if err := openGCPSource(t, srv.URL, nil).Gather(ctx, sink); err != nil {
		t.Fatal(err)
	}
	if f := sink.findings(); len(f) != 2 || f[0].SubjectKind != subjectPubSub || f[1].SubjectKind != subjectPubSub {
		t.Errorf("findings = %+v, want one for the topics and one for the subscriptions", f)
	}
}

func TestPubSubPageTokenIsEscaped(t *testing.T) {
	s := New()
	s.cfg.pubsubEndpoint = "https://pubsub.googleapis.com"
	if got := s.pubsubURL("/v1/projects/p/topics", "a+b/c="); !strings.HasSuffix(got, "?pageToken=a%2Bb%2Fc%3D") {
		t.Fatalf("url = %s", got)
	}
}
