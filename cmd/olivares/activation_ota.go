// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
	"github.com/olivaresai/olivares/core/release"
)

// errOTAVolumeNoexec is returned when a container's data volume is mounted `noexec`,
// preventing in-place binary OTA execution.
var errOTAVolumeNoexec = errors.New("ota_volume_noexec")

// errOTAVolumeUnsafe is returned when the data directory or its ota directory is one the
// probe must not create and run a file in: a symbolic link, writable by its group or by
// others, or owned by another account. The refusal's text names the remedy.
var errOTAVolumeUnsafe = errors.New("ota_volume_unsafe")

// errOTAVolumeUnchecked is returned when the probe could not look at the data volume at all
// (it could not be created, opened or written).
var errOTAVolumeUnchecked = errors.New("ota_volume_unchecked")

// otaVolumeRefusal is a refusal of the exec probe with the code a client reads and the text,
// with its remedy, a person reads.
type otaVolumeRefusal struct {
	code error
	text string
}

func (r otaVolumeRefusal) Error() string { return r.text }
func (r otaVolumeRefusal) Unwrap() error { return r.code }

// activationProbeOutcome is what an activation answers when the exec probe refused: the
// probe's own reason and remedy, under the code of that reason.
func activationProbeOutcome(err error) (code, message string) {
	switch {
	case errors.Is(err, errOTAVolumeNoexec):
		return errOTAVolumeNoexec.Error(), "License activated, but the data volume is mounted noexec so in-place binary switch cannot execute. Remount without noexec or switch container image."
	case errors.Is(err, errOTAVolumeUnsafe):
		return errOTAVolumeUnsafe.Error(), "License activated, but the in-place binary switch cannot run in the data directory: " + err.Error() + "."
	default:
		return errOTAVolumeUnchecked.Error(), "License activated, but the data volume could not be checked for the in-place binary switch: " + err.Error() + "."
	}
}

// otaVolumeCode is the code of a probe refusal, or fallback for any other error.
func otaVolumeCode(err error, fallback string) string {
	for _, code := range []error{errOTAVolumeNoexec, errOTAVolumeUnsafe} {
		if errors.Is(err, code) {
			return code.Error()
		}
	}
	return fallback
}

// licensedBuildVolumeRefusal says why the licensed build cannot run from the data volume of a
// container or a pod: the probe's own reason and remedy, and the way that needs no such volume.
func licensedBuildVolumeRefusal(err error) error {
	switch {
	case errors.Is(err, errOTAVolumeNoexec):
		return fmt.Errorf("the data volume is mounted noexec, so the licensed build cannot run from it: mount it without noexec, or run the licensed image from your own registry (%w)", err)
	case errors.Is(err, errOTAVolumeUnsafe):
		return fmt.Errorf("the licensed build cannot run from the data volume: %w. You can also run the licensed image from your own registry", err)
	default:
		return fmt.Errorf("the data volume could not be checked for the licensed build: %w", err)
	}
}

// hasV2ChannelCredential reports whether dataDir holds a non-empty `channel-credential.tok`.
func hasV2ChannelCredential(dataDir string) bool {
	if strings.TrimSpace(dataDir) == "" {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(dataDir, activation.ChannelCredentialFile))
	if err != nil {
		return false
	}
	tok := strings.TrimSpace(string(raw))
	return strings.HasPrefix(tok, activation.ChannelTokenPrefix) && len(tok) < 2048
}

// v2DownloadSetSlug maps an edition / verified license to the `/connect/v2/download/<channel>/<set>/` path slug.
func v2DownloadSetSlug(edition string, verified license.Verified) string {
	ed := strings.ToLower(strings.TrimSpace(edition))
	if ed == "" {
		now := time.Now()
		ed = strings.ToLower(strings.TrimSpace(verified.Edition(verified.Status(now))))
	}
	switch ed {
	case license.EditionEnterprise:
		return "ent"
	default:
		return "biz"
	}
}

// v2DownloadSource fetches release manifests and artifacts from the
// `/connect/v2/download/<channel>/<set>/<file>` endpoint authenticated with the
// compact Ed25519-signed channel token (`och2.…`) in HTTP Basic.
// Manifest signature and artifact SHA-256 verification happen after fetch via the
// standard upgrade pipeline's embedded OTA key, identically to gatedSource.
type v2DownloadSource struct {
	origin  string
	channel string
	setSlug string
	token   string
	client  *http.Client
	// pin, when set, is the release version asked for first: its manifest at
	// /connect/v2/download/<pin>/<set>/manifest.json. A service that does not hold it (404)
	// is asked for the channel's manifest instead, and the caller decides whether that one
	// is the version it wanted.
	pin string
}

// downloadStatusError is an HTTP answer other than 200 from the entitled download.
type downloadStatusError struct {
	file string
	code int
	body string
}

func (e *downloadStatusError) Error() string {
	return fmt.Sprintf("entitled channel download %s returned HTTP %d: %s", e.file, e.code, e.body)
}

func (s *v2DownloadSource) describe() string {
	ch := strings.TrimSpace(s.channel)
	if ch == "" {
		ch = release.ChannelStable
	}
	return fmt.Sprintf("%s/connect/v2/download/%s/%s", strings.TrimRight(s.origin, "/"), ch, s.setSlug)
}

func (s *v2DownloadSource) fetchManifest(ctx context.Context) ([]byte, []byte, error) {
	ch := strings.TrimSpace(s.channel)
	if ch == "" {
		ch = release.ChannelStable
	}
	if pin := strings.TrimSpace(s.pin); pin != "" {
		m, err := s.get(ctx, pin, "manifest.json", 4<<20)
		var status *downloadStatusError
		switch {
		case err == nil:
			sig, err := s.get(ctx, pin, "manifest.json.sig", 4<<10)
			if err != nil {
				return nil, nil, fmt.Errorf("fetch entitled release %s manifest signature: %w", pin, err)
			}
			return m, sig, nil
		case !errors.As(err, &status) || status.code != http.StatusNotFound:
			return nil, nil, fmt.Errorf("fetch entitled release %s manifest: %w", pin, err)
		}
	}
	m, err := s.get(ctx, ch, "manifest.json", 4<<20)
	if err != nil {
		return nil, nil, fmt.Errorf("fetch entitled channel manifest: %w", err)
	}
	sig, err := s.get(ctx, ch, "manifest.json.sig", 4<<10)
	if err != nil {
		return nil, nil, fmt.Errorf("fetch entitled channel manifest signature: %w", err)
	}
	return m, sig, nil
}

func (s *v2DownloadSource) fetchArtifact(ctx context.Context, m release.Manifest, a release.Artifact, w io.Writer) error {
	ver := strings.TrimSpace(m.Version)
	if ver == "" || ver == "." || ver == ".." || strings.Contains(ver, "..") || strings.ContainsAny(ver, "/\\?#") {
		return fmt.Errorf("entitled channel download: invalid manifest version %q", ver)
	}
	file := strings.TrimSpace(a.Filename)
	if file == "" || strings.ContainsAny(file, "/\\?#") || file == "." || file == ".." {
		return fmt.Errorf("entitled channel download: invalid artifact filename %q", file)
	}
	return s.getTo(ctx, ver, file, maxArtifactBytes, w)
}

func (s *v2DownloadSource) get(ctx context.Context, segment, file string, maxBytes int64) ([]byte, error) {
	var buf bytes.Buffer
	if err := s.getTo(ctx, segment, file, maxBytes, &buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (s *v2DownloadSource) getTo(ctx context.Context, segment, file string, maxBytes int64, w io.Writer) error {
	endpoint := strings.TrimRight(s.origin, "/") + "/connect/v2/download/" + segment + "/" + s.setSlug + "/" + file
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.SetBasicAuth("license", s.token)
	req.Header.Set("User-Agent", "olivares/"+version)
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return &downloadStatusError{file: file, code: resp.StatusCode, body: strings.TrimSpace(string(body))}
	}
	return copyBounded(w, resp.Body, maxBytes)
}

// probeVolumeExec checks whether `<dataDir>/ota` allows executing binaries.
// A variable so unit tests can stand a noexec volume in without root mounts.
var probeVolumeExec = probeVolumeExecOS

// buildV2DownloadSource constructs a v2DownloadSource from dataDir's channel-credential.tok
// when a key activation is present and no explicit token/connect override was requested.
func buildV2DownloadSource(dataDir, channel, edition, endpoint string, verified license.Verified, client *http.Client) (*v2DownloadSource, error) {
	raw, err := os.ReadFile(filepath.Join(dataDir, activation.ChannelCredentialFile))
	if err != nil {
		return nil, err
	}
	tok := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(tok, activation.ChannelTokenPrefix) {
		return nil, errors.New("entitled channel credential is malformed")
	}
	origin := strings.TrimSpace(endpoint)
	if origin == "" {
		origin, err = activation.BaseURL(osGetenv)
		if err != nil {
			return nil, err
		}
	}
	return &v2DownloadSource{
		origin:  origin,
		channel: channel,
		setSlug: v2DownloadSetSlug(edition, verified),
		token:   tok,
		client:  client,
	}, nil
}
