// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/airgap"
)

func TestSafeTarNameCoverage(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		want    string
		wantErr bool
	}{
		{name: "simple root file", in: "olivares", want: "olivares"},
		{name: "dot-slash relative path", in: "./bin/olivares", want: "bin/olivares"},
		{name: "leading slash normalized to relative", in: "/bin/olivares", want: "bin/olivares"},
		{name: "nested dotdot cleaned within root", in: "a/b/../olivares", want: "a/olivares"},
		{name: "leading parent traversal clamped to relative", in: "../olivares", want: "olivares"},
		{name: "empty path rejected", in: "", wantErr: true},
		{name: "bare slash rejected", in: "/", wantErr: true},
		{name: "bare dot rejected", in: ".", wantErr: true},
		{name: "bare dotdot rejected", in: "..", wantErr: true},
		{name: "backslash separator rejected", in: `..\evil`, wantErr: true},
		{name: "nested backslash rejected", in: `dir\olivares`, wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := safeTarName(tc.in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("safeTarName(%q) = %q, nil; want error", tc.in, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("safeTarName(%q) unexpected error: %v", tc.in, err)
			}
			if got != tc.want {
				t.Errorf("safeTarName(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

type upgradeTestTarEntry struct {
	name     string
	body     string
	typeflag byte
}

func buildUpgradeTestTar(t *testing.T, entries []upgradeTestTarEntry, gzipped bool) []byte {
	t.Helper()
	var tarBuf bytes.Buffer
	tw := tar.NewWriter(&tarBuf)
	for _, e := range entries {
		tf := e.typeflag
		if tf == 0 {
			tf = tar.TypeReg
		}
		hdr := &tar.Header{
			Name:     e.name,
			Mode:     0o755,
			Size:     int64(len(e.body)),
			Typeflag: tf,
		}
		if tf == tar.TypeDir {
			hdr.Size = 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if tf == tar.TypeReg && len(e.body) > 0 {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if !gzipped {
		return tarBuf.Bytes()
	}
	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	if _, err := gw.Write(tarBuf.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return gzBuf.Bytes()
}

func TestLooksLikeTarAndPickTarBinary(t *testing.T) {
	tarBytes := buildUpgradeTestTar(t, []upgradeTestTarEntry{{name: "olivares", body: "bin"}}, false)

	if !looksLikeTar(tarBytes) {
		t.Error("looksLikeTar(valid tar) = false, want true")
	}
	if looksLikeTar([]byte("short")) {
		t.Error("looksLikeTar(short) = true, want false")
	}
	if looksLikeTar(bytes.Repeat([]byte("x"), 300)) {
		t.Error("looksLikeTar(non-tar) = true, want false")
	}

	br := bufio.NewReader(bytes.NewReader(tarBytes))
	if !looksLikeTarStream(br) {
		t.Error("looksLikeTarStream(valid tar) = false, want true")
	}
	if br.Buffered() < 265 {
		t.Errorf("looksLikeTarStream consumed stream instead of peeking (buffered=%d)", br.Buffered())
	}

	cases := []struct {
		name      string
		entries   []upgradeTestTarEntry
		wantIdx   int
		wantErr   bool
		wantSubst string
	}{
		{
			name: "root-level binary beats earlier nested match",
			entries: []upgradeTestTarEntry{
				{name: "bin/", typeflag: tar.TypeDir},
				{name: "bin/olivares", body: "nested"},
				{name: "olivares", body: "root"},
			},
			wantIdx: 2,
		},
		{
			name: "nested match used when no root-level match exists",
			entries: []upgradeTestTarEntry{
				{name: "README.md", body: "docs"},
				{name: "sub/olivares", body: "nested"},
			},
			wantIdx: 1,
		},
		{
			name: "missing target binary returns error",
			entries: []upgradeTestTarEntry{
				{name: "LICENSE", body: "agpl"},
			},
			wantErr:   true,
			wantSubst: "does not contain",
		},
		{
			name: "backslash entry name is rejected",
			entries: []upgradeTestTarEntry{
				{name: `sub\olivares`, body: "evil"},
			},
			wantErr:   true,
			wantSubst: "backslash",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := buildUpgradeTestTar(t, tc.entries, false)
			idx, err := pickTarBinary(bytes.NewReader(raw), "olivares")
			if tc.wantErr {
				if err == nil {
					t.Fatalf("pickTarBinary() = %d, nil; want error", idx)
				}
				if tc.wantSubst != "" && !strings.Contains(err.Error(), tc.wantSubst) {
					t.Errorf("error = %q, want substring %q", err.Error(), tc.wantSubst)
				}
				return
			}
			if err != nil {
				t.Fatalf("pickTarBinary() unexpected error: %v", err)
			}
			if idx != tc.wantIdx {
				t.Errorf("pickTarBinary() = %d, want %d", idx, tc.wantIdx)
			}
		})
	}
}

func TestExtractBinaryToAndOpenBundle(t *testing.T) {
	t.Run("extracts root binary from gzipped tar over earlier nested copy", func(t *testing.T) {
		archive := buildUpgradeTestTar(t, []upgradeTestTarEntry{
			{name: "bin/olivares", body: "nested-binary"},
			{name: "olivares", body: "root-binary"},
		}, true)
		var out bytes.Buffer
		err := extractBinaryTo(func() (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(archive)), nil
		}, "olivares", &out)
		if err != nil {
			t.Fatalf("extractBinaryTo(tar.gz): %v", err)
		}
		if out.String() != "root-binary" {
			t.Errorf("extracted = %q, want root-binary", out.String())
		}
	})

	t.Run("extracts bare uncompressed and gzipped executables", func(t *testing.T) {
		bare := []byte("\x7fELF-bare-binary")
		var out bytes.Buffer
		if err := extractBinaryTo(func() (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(bare)), nil
		}, "olivares", &out); err != nil {
			t.Fatalf("extractBinaryTo(bare): %v", err)
		}
		if !bytes.Equal(out.Bytes(), bare) {
			t.Errorf("bare extracted = %q, want %q", out.Bytes(), bare)
		}

		var gz bytes.Buffer
		gw := gzip.NewWriter(&gz)
		if _, err := gw.Write(bare); err != nil {
			t.Fatal(err)
		}
		if err := gw.Close(); err != nil {
			t.Fatal(err)
		}
		out.Reset()
		if err := extractBinaryTo(func() (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(gz.Bytes())), nil
		}, "olivares", &out); err != nil {
			t.Fatalf("extractBinaryTo(bare.gz): %v", err)
		}
		if !bytes.Equal(out.Bytes(), bare) {
			t.Errorf("gzipped bare extracted = %q, want %q", out.Bytes(), bare)
		}
	})

	t.Run("openBundle handles directory, archive, and missing path", func(t *testing.T) {
		dir := t.TempDir()
		gotDir, cleanup, err := openBundle(dir)
		if err != nil || gotDir != dir || cleanup != nil {
			t.Fatalf("openBundle(dir) = (%q, %v, %v), want (%q, nil, nil)", gotDir, cleanup != nil, err, dir)
		}

		bundlePath := filepath.Join(dir, "release.tar.gz")
		archive := buildUpgradeTestTar(t, []upgradeTestTarEntry{
			{name: "manifest.json", body: `{"version":"1.0.0"}`},
			{name: "nested/checksums.txt", body: "abc  olivares\n"},
		}, true)
		if err := os.WriteFile(bundlePath, archive, 0o600); err != nil {
			t.Fatal(err)
		}

		unpacked, cleanup, err := openBundle(bundlePath)
		if err != nil {
			t.Fatalf("openBundle(tar.gz): %v", err)
		}
		if cleanup == nil {
			t.Fatal("expected non-nil cleanup function for archive bundle")
		}
		gotManifest, err := os.ReadFile(filepath.Join(unpacked, "manifest.json"))
		if err != nil || string(gotManifest) != `{"version":"1.0.0"}` {
			t.Errorf("manifest.json = (%q, %v)", string(gotManifest), err)
		}
		cleanup()
		if _, err := os.Stat(unpacked); !os.IsNotExist(err) {
			t.Errorf("cleanup did not remove unpacked temp dir %q", unpacked)
		}

		if _, _, err := openBundle(filepath.Join(dir, "missing.tar.gz")); err == nil {
			t.Fatal("openBundle(missing) = nil error, want error")
		}
	})

	t.Run("untarToDir rejects unsafe backslash member", func(t *testing.T) {
		badTar := buildUpgradeTestTar(t, []upgradeTestTarEntry{
			{name: `..\escape.txt`, body: "bad"},
		}, false)
		if err := untarToDir(bytes.NewReader(badTar), t.TempDir(), airgap.ArchiveOptions{MaxTotalBytes: 1 << 20, MaxEntries: 10}); err == nil {
			t.Fatal("expected untarToDir to reject backslash member")
		}
	})

	t.Run("untarToDir stops at its limits", func(t *testing.T) {
		three := buildUpgradeTestTar(t, []upgradeTestTarEntry{
			{name: "a", body: "1234"}, {name: "b", body: "1234"}, {name: "c", body: "1234"},
		}, false)
		for limits, fits := range map[airgap.ArchiveOptions]bool{
			{MaxTotalBytes: 12, MaxEntries: 3}: true,
			{MaxTotalBytes: 11, MaxEntries: 3}: false,
			{MaxTotalBytes: 12, MaxEntries: 2}: false,
		} {
			dir := t.TempDir()
			err := untarToDir(bytes.NewReader(three), dir, limits)
			if (err == nil) != fits {
				t.Errorf("12 bytes in 3 files with %+v: %v", limits, err)
			}
			if _, err := os.Stat(filepath.Join(dir, "c")); (err == nil) != fits {
				t.Errorf("the last file with %+v: %v", limits, err)
			}
		}
	})
}

func TestDisplayEndpointAndReleaseTag(t *testing.T) {
	endpointCases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "https strips userinfo, path, query, and fragment", raw: "HTTPS://user:secret@updates.example.com:8443/v1/manifest?tok=1#frag", want: "https://updates.example.com:8443"},
		{name: "http preserves host without port", raw: "http://127.0.0.1/path", want: "http://127.0.0.1"},
		{name: "ftp scheme rejected", raw: "ftp://updates.example.com/file", want: displayEndpointUnavailable},
		{name: "empty host rejected", raw: "https:///only-path", want: displayEndpointUnavailable},
		{name: "non-ASCII host rejected", raw: "https://exämple.com", want: displayEndpointUnavailable},
		{name: "over-length endpoint rejected", raw: "https://" + strings.Repeat("a", displayEndpointMaxLen) + ".example.com", want: displayEndpointUnavailable},
		{name: "malformed URL rejected", raw: "://bad", want: displayEndpointUnavailable},
	}

	for _, tc := range endpointCases {
		t.Run("endpoint/"+tc.name, func(t *testing.T) {
			if got := displayEndpoint(tc.raw); got != tc.want {
				t.Errorf("displayEndpoint(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}

	tagCases := []struct {
		name string
		tag  string
		want string
	}{
		{name: "empty tag stays empty", tag: "", want: ""},
		{name: "valid semver tag", tag: "v1.2.3-rc.1", want: "v1.2.3-rc.1"},
		{name: "space in tag replaced with unavailable label", tag: "v1.2.3 bad", want: displayReleaseTagUnavailable},
		{name: "control character in tag replaced", tag: "v1.2.3\n", want: displayReleaseTagUnavailable},
		{name: "over-length tag replaced", tag: strings.Repeat("v", displayReleaseTagMaxLen+1), want: displayReleaseTagUnavailable},
	}

	for _, tc := range tagCases {
		t.Run("tag/"+tc.name, func(t *testing.T) {
			if got := displayReleaseTag(tc.tag); got != tc.want {
				t.Errorf("displayReleaseTag(%q) = %q, want %q", tc.tag, got, tc.want)
			}
		})
	}

	if displayEndpointSafe("") {
		t.Error("displayEndpointSafe(\"\") = true, want false")
	}
	if displayEndpointSafe("has space") {
		t.Error("displayEndpointSafe(\"has space\") = true, want false")
	}
	if !displayEndpointSafe("https://updates.example.com") {
		t.Error("displayEndpointSafe(valid) = false, want true")
	}
}

func TestUpgradeTransportAndStatusErrors(t *testing.T) {
	statusErr := &httpStatusError{status: http.StatusNotFound, url: "https://updates.example.com"}
	if !isHTTPStatus(fmt.Errorf("wrapped: %w", statusErr), http.StatusNotFound) {
		t.Error("isHTTPStatus failed to match wrapped 404")
	}
	if isHTTPStatus(statusErr, http.StatusForbidden) {
		t.Error("isHTTPStatus falsely matched 403 for 404")
	}
	if statusErr.Error() != "GET https://updates.example.com returned 404" {
		t.Errorf("httpStatusError.Error() = %q", statusErr.Error())
	}

	if wrapTransportMethod(http.MethodPost, "https://updates.example.com", nil) != nil {
		t.Error("wrapTransportMethod(nil) != nil")
	}

	// Verify userinfo never leaks in Error() while Unwrap retains *url.Error.
	rawErr := &url.Error{Op: "Get", URL: "https://tok:supersecret@updates.example.com/a", Err: errors.New("dial tcp timeout")}
	wrapped := wrapUpgradeTransport("https://tok:supersecret@updates.example.com/a", rawErr)
	if strings.Contains(wrapped.Error(), "supersecret") {
		t.Errorf("wrapped error leaked credential: %q", wrapped.Error())
	}
	if !strings.Contains(wrapped.Error(), "GET https://updates.example.com: network error") {
		t.Errorf("unexpected wrapped error text: %q", wrapped.Error())
	}
	var ue *url.Error
	if !errors.As(wrapped, &ue) {
		t.Error("Unwrap did not preserve *url.Error")
	}
	// Re-wrapping an already-safe *upgradeTransportError returns it directly.
	if wrapTransportMethod(http.MethodPost, "https://other.example.com", wrapped) != wrapped {
		t.Error("re-wrapping *upgradeTransportError did not return the original pointer")
	}

	// Malformed or oversized HTTP method falls back to REQUEST.
	badMethodErr := wrapTransportMethod("BAD/METHOD:1", "https://updates.example.com", errors.New("boom"))
	if !strings.HasPrefix(badMethodErr.Error(), "REQUEST https://updates.example.com:") {
		t.Errorf("bad method error = %q, want REQUEST prefix", badMethodErr.Error())
	}

	// upgradeInnerMessage surfaces redirect refusals and stall errors explicitly.
	redir := newUpgradeRedirectRefusal("https://a.example.com/x", "http://b.example.com/y")
	if got := upgradeInnerMessage(fmt.Errorf("wrap: %w", redir)); !strings.Contains(got, "refusing to follow a redirect") {
		t.Errorf("upgradeInnerMessage(redirect) = %q", got)
	}

	stalled := &upgradeStallError{after: 15 * time.Second}
	if got := upgradeInnerMessage(stalled); !strings.Contains(got, "no data received for 15s") {
		t.Errorf("upgradeInnerMessage(stall) = %q", got)
	}

	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(stalled)
	if got := stallCause(ctx, context.Canceled); got != stalled {
		t.Errorf("stallCause(stalled ctx) = %v, want %v", got, stalled)
	}
	plainCtx, plainCancel := context.WithCancel(context.Background())
	plainCancel()
	if got := stallCause(plainCtx, context.Canceled); !errors.Is(got, context.Canceled) {
		t.Errorf("stallCause(plain ctx) = %v, want context.Canceled", got)
	}
}
