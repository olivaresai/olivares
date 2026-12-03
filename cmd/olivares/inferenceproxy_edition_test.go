// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/license"
)

// serveWithInferenceProxy runs the engine as `olivares serve` does, with the inference proxy
// configured on its own free loopback address and its module selected, and reports, once every
// listener is held (the announcement), whether that address was bound and refuses a dial.
// edition, when set, is the running edition the proxy listener follows.
func serveWithInferenceProxy(t *testing.T, edition func(*engine) string) (bound, refused bool) {
	t.Helper()
	dataDir := t.TempDir()
	if err := saveNodeModuleSelection(dataDir, append(standardModuleSelection(), "inferenceproxy"), time.Now()); err != nil {
		t.Fatal(err)
	}
	// Hold all three loopback sockets together before releasing them so http, grpc, and
	// proxy addresses never draw the same port from the reuse window.
	proxyLn, proxyAddr := bindAnnounceOccupy(t)
	httpLn, httpAddr := bindAnnounceOccupy(t)
	grpcLn, grpcAddr := bindAnnounceOccupy(t)
	_ = proxyLn.Close()
	_ = httpLn.Close()
	_ = grpcLn.Close()
	writeInferenceProxyRawConfig(t, `{"surface":"direct","listen":"`+proxyAddr+`"}`)
	if edition != nil {
		saved := inferenceProxyEdition
		inferenceProxyEdition = edition
		t.Cleanup(func() { inferenceProxyEdition = saved })
	}
	opts := bindAnnounceInsecureOpts(dataDir, httpAddr, grpcAddr)
	var addrs []string
	opts.bindListener = func(ctx context.Context, addr string, reuse bool) (net.Listener, error) {
		l, err := bindServeListener(ctx, addr, reuse)
		if err == nil && addr != proxyAddr && l.Addr().String() == proxyAddr {
			// An unrelated ":0" surface (such as hook-pep) can collide with the just-freed proxyAddr.
			other, err2 := bindServeListener(ctx, addr, reuse)
			_ = l.Close()
			l, err = other, err2
		}
		if err == nil {
			addrs = append(addrs, l.Addr().String())
		}
		return l, err
	}
	stop := errors.New("stop after the announcement")
	err := runEngine(context.Background(), io.Discard, opts, func(context.Context, io.Writer, *engine, consoleAddress) error {
		bound = slices.Contains(addrs, proxyAddr)
		refused = serveListenersDialRefused(t, proxyAddr)
		return stop
	})
	if !errors.Is(err, stop) {
		t.Fatalf("serve = %v; want it to reach the announcement", err)
	}
	return bound, refused
}

// The inference proxy is Olivares AI Engineer (modules.json inferenceproxy).
// A Community engine with the proxy configured and its module selected opens no listener on the
// configured address. The control is the same serve at Engineer, which the licensed build binds:
// the setup reaches the listener, so the Community answer is the edition's and not a missing
// dependency. A Community build carries no proxy (wire_inferenceproxy_noenterprise.go), so
// there it binds nothing at Engineer either.
func TestCommunityServeOpensNoInferenceProxyListener(t *testing.T) {
	if bound, refused := serveWithInferenceProxy(t, nil); bound || !refused {
		t.Fatalf("Community serve: the inference proxy address bound=%v, dial refused=%v; want nothing listening", bound, refused)
	}
	carried := thisEdition.name != "community"
	if bound, _ := serveWithInferenceProxy(t, func(*engine) string { return license.EditionEngineer }); bound != carried {
		t.Fatalf("control: serve at Engineer bound the inference proxy address %v, want %v (the build carries the proxy: %v)", bound, carried, carried)
	}
}

// engineerLeaseBase is the base line of an Olivares AI Engineer license right after purchase: a
// 72 h lease inside an annual paid term (refundWindowBase with the Engineer product).
var engineerLeaseBase = strings.Replace(refundWindowBase, `"product_id":"pdt_business"`, `"product_id":"self_hosted.engineer"`, 1)

// The listener stops when the license lapses. A dev-key-signed
// Engineer credential, the one the license service mints, includes the proxy while its lease
// runs; once the clock passes it, the running edition is Community, the watcher shuts the
// listener down, and the engine is not told that a listener failed, so it keeps serving.
func TestInferenceProxyListenerStopsWhenTheLicenceLapses(t *testing.T) {
	pub := license.DefaultPublicKey()
	if len(pub) == 0 {
		t.Skip("this build embeds no verification key")
	}
	var now atomic.Pointer[time.Time]
	set := func(at time.Time) { now.Store(&at) }
	set(time.Date(2026, 10, 13, 12, 0, 0, 0, time.UTC)) // inside the lease
	svc, _, _ := newTestLicenseService(t)
	svc.holder = newLicenseHolder(pub, licenseSource{Blob: signBaseOnlyCredentialV3(t, refundWindowIssuedAt, engineerLeaseBase), Kind: licenseSourceDataDir},
		func() time.Time { return *now.Load() }, discardLogger())
	// The same read the API's running edition takes on a licensed build (api.Server.licenseStatus).
	included := func() bool { return inferenceProxyIncluded(svc.LicenseDisplay().LicensedEdition) }
	if !included() {
		t.Fatalf("premise: a live Engineer license entitles %q; want engineer", svc.LicenseDisplay().LicensedEdition)
	}

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := lis.Addr().String()
	srv := &http.Server{Addr: addr, ReadHeaderTimeout: time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })}
	errCh := make(chan error, 1)
	var lapsed atomic.Bool
	go serveEditionListener(srv, lis, true, discardLogger(), errCh, &lapsed)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go watchInferenceProxyEdition(ctx, srv, included, 10*time.Millisecond, &lapsed, discardLogger())

	res, err := http.Get("http://" + addr + "/v1/messages")
	if err != nil || res.StatusCode != http.StatusNoContent {
		t.Fatalf("while the license is live: %v %v; want the listener to answer", res, err)
	}
	_ = res.Body.Close()

	set(time.Date(2027, 12, 1, 0, 0, 0, 0, time.UTC)) // past the lease, the paid term and any grace
	if included() {
		t.Fatalf("premise: a lapsed license still entitles %q", svc.LicenseDisplay().LicensedEdition)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !serveListenersDialRefused(t, addr) {
		if time.Now().After(deadline) {
			t.Fatal("the inference proxy still listens five seconds after its license lapsed")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !lapsed.Load() {
		t.Fatal("the listener closed without the edition watcher stopping it")
	}
	select {
	case err := <-errCh:
		t.Fatalf("the edition stop reached the engine as a listener failure (%v): it would drain every other listener", err)
	case <-time.After(200 * time.Millisecond):
	}
}
