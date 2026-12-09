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
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
	"github.com/olivaresai/olivares/core/release"
)

// errOTAVolumeNoexec is returned when a container's data volume is mounted `noexec`,
// preventing in-place binary OTA execution (`#S2-F4`).
var errOTAVolumeNoexec = errors.New("ota_volume_noexec")

// hasV2ChannelCredential reports whether dataDir holds a non-empty Stage 2 `channel-credential.tok`.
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

// v2DownloadSource fetches release manifests and artifacts from the Stage 2
// `/connect/v2/download/<channel>/<set>/<file>` endpoint authenticated with the
// compact Ed25519-signed channel token (`och2.…`) in HTTP Basic (`#S2-F4`).
// Manifest signature and artifact SHA-256 verification happen after fetch via the
// standard upgrade pipeline's embedded OTA key, identically to gatedSource.
type v2DownloadSource struct {
	origin  string
	channel string
	setSlug string
	token   string
	client  *http.Client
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
		return fmt.Errorf("entitled channel download %s returned HTTP %d: %s", file, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return copyBounded(w, resp.Body, maxBytes)
}

// probeVolumeExec checks whether `<dataDir>/ota` allows executing binaries (`#S2-F4`).
// On Linux volumes mounted `noexec`, executing a probe file fails with EACCES/EPERM,
// in which case we return errOTAVolumeNoexec so the caller reports clear guidance to
// remount without `noexec` or switch to the licensed container image.
func probeVolumeExec(dataDir string) error {
	if runtime.GOOS != "linux" {
		return nil
	}
	otaDir := filepath.Join(dataDir, appliedDirName)
	if err := os.MkdirAll(otaDir, 0o700); err != nil {
		return fmt.Errorf("prepare %s: %w", otaDir, err)
	}
	// Copy the current executable's tiny self-probe or test with a minimal POSIX sh script if /bin/sh exists.
	// Better: check if we can execute a tiny script OR check exec permission on a probe binary.
	shPath := "/bin/sh"
	if _, err := os.Stat(shPath); err != nil {
		// Distroless container with no /bin/sh: check by hardlinking/copying nothing?
		// Wait: on distroless, probe via copying /proc/self/exe isn't needed if statfs reports ST_NOEXEC.
		return probeNoexecStatfs(otaDir)
	}
	f, err := os.CreateTemp(otaDir, ".exec-probe-*")
	if err != nil {
		return fmt.Errorf("create exec probe in %s: %w", otaDir, err)
	}
	probePath := f.Name()
	defer func() { _ = os.Remove(probePath) }()
	if _, err := f.WriteString("#!/bin/sh\nexit 0\n"); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Chmod(0o700); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	// #nosec G204 -- executes the temporary noexec probe file created in otaDir
	if err := exec.Command(probePath).Run(); err != nil {
		if errors.Is(err, os.ErrPermission) || strings.Contains(strings.ToLower(err.Error()), "permission denied") {
			return fmt.Errorf("%w: data volume %s is mounted noexec; remount without noexec or pull the licensed container image", errOTAVolumeNoexec, otaDir)
		}
		// Fallback to statfs check in case /bin/sh interpreter itself was unavailable.
		return probeNoexecStatfs(otaDir)
	}
	return nil
}

// buildV2DownloadSource constructs a v2DownloadSource from dataDir's channel-credential.tok
// when Stage 2 activation is present and no explicit token/connect override was requested.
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
