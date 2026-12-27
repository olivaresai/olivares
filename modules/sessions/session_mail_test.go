// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/webpush"
	"github.com/olivaresai/olivares/modules/internal/oastest"
)

// fakeMail is the deployment's mail of a test: it answers one address for every person and
// records every message.
type fakeMail struct {
	mu      sync.Mutex
	asked   []string
	sent    []mailSent
	address string
}

type mailSent struct {
	tenant model.TenantID
	owner  string
	mail   AttentionMail
}

func (f *fakeMail) Address(_ context.Context, owner string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, owner)
	return f.address, nil
}

func (f *fakeMail) Send(_ context.Context, tenant model.TenantID, owner string, mail AttentionMail) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, mailSent{tenant, owner, mail})
	return nil
}

func (f *fakeMail) all() []mailSent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]mailSent(nil), f.sent...)
}

func TestEmailRouteAnswers503WithoutMailSettings(t *testing.T) {
	h := newHarness(t, New())
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "mail-none")
	alice := h.viewerToken(admin, tenant, "a@mail-none.io")
	r := h.do("GET", "/v1/m/sessions/email", alice, tenantHdr(tenant))
	if r.code != http.StatusServiceUnavailable || !strings.Contains(r.raw, "mail settings") {
		t.Fatalf("email = %d %s, want 503 naming the server's mail settings", r.code, r.raw)
	}
}

// The route answers the caller's own address and nothing about the server's mail: no
// destination, host or credential.
func TestEmailRouteAnswersTheCallersOwnAddress(t *testing.T) {
	h := newHarness(t, New())
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "mail-own")
	alice := h.viewerToken(admin, tenant, "a@mail-own.io")
	fm := &fakeMail{address: "a@mail-own.io"}
	h.m.rt.Mailer = fm
	r := h.do("GET", "/v1/m/sessions/email", alice, tenantHdr(tenant))
	if r.code != http.StatusOK || r.body["address"] != "a@mail-own.io" || len(r.body) != 1 {
		t.Fatalf("email = %d %s, want only the caller's address", r.code, r.raw)
	}
	if len(fm.asked) != 1 || fm.asked[0] == "" {
		t.Fatalf("addresses asked for %v, want the caller's user id", fm.asked)
	}
	if r := h.do("GET", "/v1/m/sessions/email", "", tenantHdr(tenant)); r.code != http.StatusUnauthorized {
		t.Fatalf("anonymous = %d, want 401", r.code)
	}
}

// An ended session mails its launcher when they chose email for that event, with no Web
// Push sender at all: the two channels are independent.
func TestAnEndedSessionMailsItsLauncherWhenChosen(t *testing.T) {
	fr := &fakeRunner{initSID: dupID}
	h, admin, tenant, profile, _ := profiledHTTP(t, fr, &testClock{now: baseTime})
	fm := &fakeMail{}
	h.m.rt.Mailer = fm
	var asked []string
	var mu sync.Mutex
	h.m.rt.EmailAllowed = func(_ context.Context, gotTenant model.TenantID, owner, kind string) (bool, error) {
		mu.Lock()
		defer mu.Unlock()
		if gotTenant != tenant {
			t.Errorf("email choice read in tenant %s, want %s", gotTenant, tenant)
		}
		asked = append(asked, owner+":"+kind)
		return true, nil
	}
	run, _ := launchProfiledHTTP(t, h, admin, tenant, profile)
	launcher := launcherOf(t, h.m, tenant, run)
	fr.lastProc().finish(0)
	waitFor(t, "the mail", func() bool { return len(fm.all()) == 1 })
	time.Sleep(50 * time.Millisecond) // a second, wrong mail would land by now
	sent := fm.all()
	if len(sent) != 1 || sent[0].owner != launcher || sent[0].tenant != tenant {
		t.Fatalf("mails = %+v, want one to the launcher %s", sent, launcher)
	}
	got := sent[0].mail
	if got.Kind != pushFinished || got.URL != "/sessions?session=run%3A"+run+"&pane=narrative" {
		t.Fatalf("mail = %+v", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(asked) != 1 || asked[0] != launcher+":"+pushFinished {
		t.Fatalf("email choices read = %v", asked)
	}
}

// slowPush is a push service that answers nothing: each send waits until its context ends,
// or until the test lets it go.
type slowPush struct {
	tried   chan struct{}
	release chan struct{}
}

func (f *slowPush) PublicKey() string { return "BFakeApplicationServerKey" }

func (f *slowPush) Send(ctx context.Context, _ webpush.Subscription, _ []byte, _ webpush.Options) error {
	select {
	case f.tried <- struct{}{}:
	default:
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-f.release:
		return nil
	}
}

// A push service that hangs must not use up the mail's time: the mail goes while the push
// still waits, well inside the push budget.
func TestASlowPushDoesNotHoldTheMail(t *testing.T) {
	fr := &fakeRunner{initSID: dupID}
	h, admin, tenant, profile, _ := profiledHTTP(t, fr, &testClock{now: baseTime})
	slow := &slowPush{tried: make(chan struct{}, 1), release: make(chan struct{})}
	defer close(slow.release)
	h.m.rt.PushSender = slow
	fm := &fakeMail{}
	h.m.rt.Mailer = fm
	h.m.rt.EmailAllowed = func(context.Context, model.TenantID, string, string) (bool, error) { return true, nil }
	run, _ := launchProfiledHTTP(t, h, admin, tenant, profile)
	seedPush(t, h.st, tenant, launcherOf(t, h.m, tenant, run), pushEndpoint("slow-phone"))
	fr.lastProc().finish(0)
	select {
	case <-slow.tried:
	case <-time.After(testHangBound):
		t.Fatal("no push was tried")
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(fm.all()) == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("no mail within 5s while the push waits (push budget %s)", pushDeliveryBudget)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A session mail always says which session: an unnamed one goes by its title, then by its
// reference.
func TestMailNamesAnUnnamedSession(t *testing.T) {
	fr := &fakeRunner{initSID: dupID}
	h, _, tenant, _, _ := profiledHTTP(t, fr, &testClock{now: baseTime})
	fm := &fakeMail{}
	h.m.rt.EmailAllowed = func(context.Context, model.TenantID, string, string) (bool, error) { return true, nil }
	for _, tc := range []struct {
		run  model.Record
		want string
	}{
		{model.Record{colRunRef: "run-one", colRunName: "Review", colRunTitle: "Fix the build"}, "Review"},
		{model.Record{colRunRef: "run-one", colRunTitle: "Fix the build"}, "Fix the build"},
		{model.Record{colRunRef: "run-one"}, "run-one"},
	} {
		h.m.deliverMail(context.Background(), fm, tenant, model.NewID().String(), pushFinished, AttentionMail{Kind: pushFinished, Name: mailName(tc.run), URL: noticePath(tc.run)})
		sent := fm.all()
		if got := sent[len(sent)-1].mail.Name; got != tc.want {
			t.Errorf("mail names %q, want %q", got, tc.want)
		}
	}
}

// Email is opt-in: a choice that says no, or an engine that cannot read choices, mails nothing.
func TestMailChecksTheLaunchersEmailChoice(t *testing.T) {
	for _, tc := range []struct {
		name    string
		allowed func(context.Context, model.TenantID, string, string) (bool, error)
	}{
		{"not chosen", func(context.Context, model.TenantID, string, string) (bool, error) { return false, nil }},
		{"no choice reader", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fr := &fakeRunner{initSID: dupID}
			h, _, tenant, _, _ := profiledHTTP(t, fr, &testClock{now: baseTime})
			fm := &fakeMail{}
			h.m.rt.Mailer = fm
			h.m.rt.EmailAllowed = tc.allowed
			h.m.deliverMail(context.Background(), fm, tenant, model.NewID().String(), pushFinished, AttentionMail{Kind: pushFinished, Name: "Review", URL: "/sessions"})
			if sent := fm.all(); len(sent) != 0 {
				t.Fatalf("mailed %+v", sent)
			}
		})
	}
}

func TestEmailRouteIsPublishedWithItsShape(t *testing.T) {
	t.Parallel()
	op := oastest.Op(t, New(), "get", "/v1/m/sessions/email")
	responses := oastest.Map(t, op["responses"], "responses")
	ok := oastest.Map(t, oastest.Map(t, oastest.Map(t, responses["200"], "200")["content"], "content")["application/json"], "JSON")
	schema := oastest.Map(t, ok["schema"], "schema")
	if got := oastest.Strings(schema["required"]); len(got) != 1 || got[0] != "address" || schema["additionalProperties"] != false {
		t.Fatalf("200 schema = %#v", schema)
	}
	if responses["503"] == nil {
		t.Fatal("no 503 for a server without mail settings")
	}
}
