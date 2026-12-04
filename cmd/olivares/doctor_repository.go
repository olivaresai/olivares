// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// An Olivares appliance reads its updates from a dnf repository: the public one, `olivares.repo`, on a Community Server,
// or the licensed channel's `olivares-entitled.repo`, one of them enabled per edition. The public file carries
// skip_if_unavailable=1, so while its metadata cannot be read dnf skips it and still applies the OS updates.
// That skip is silent, so doctor says it: it fetches <baseurl>/repodata/repomd.xml, one read that starts nothing, and warns
// when it does not answer.

// doctorRepoFiles are the two repository files of the editions, the licensed channel first.
var doctorRepoFiles = []string{"olivares-entitled.repo", "olivares.repo"}

// doctorRepoTimeout caps the fetch; --timeout may only make it shorter.
const doctorRepoTimeout = 5 * time.Second

type doctorRepo struct{ baseURL, username, password string }

// doctorEnabledRepo returns the first enabled section of an Olivares repository file that names a plain http(s)
// address. A baseurl with $variables is not expanded here, so it is not checked.
func doctorEnabledRepo(body []byte) (doctorRepo, bool) {
	var id string
	var keys map[string]string
	pick := func() (doctorRepo, bool) {
		if !strings.HasPrefix(id, "olivares") {
			return doctorRepo{}, false
		}
		if on, err := strconv.ParseBool(keys["enabled"]); err == nil && !on {
			return doctorRepo{}, false
		}
		fields := strings.FieldsFunc(keys["baseurl"], func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
		if len(fields) == 0 || strings.Contains(fields[0], "$") {
			return doctorRepo{}, false
		}
		u, err := url.Parse(fields[0])
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return doctorRepo{}, false
		}
		return doctorRepo{strings.TrimRight(fields[0], "/"), keys["username"], keys["password"]}, true
	}
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "" || line[0] == '#' || line[0] == ';':
		case line[0] == '[' && line[len(line)-1] == ']':
			if repo, ok := pick(); ok {
				return repo, true
			}
			id, keys = line[1:len(line)-1], map[string]string{}
		default:
			if key, value, ok := strings.Cut(line, "="); ok && keys != nil {
				keys[strings.TrimSpace(key)] = strings.TrimSpace(value)
			}
		}
	}
	return pick()
}

// doctorUpdateRepository reports whether the enabled Olivares repository answers. It returns false, and doctor adds
// nothing, when the host has no such repository (any host that is not an appliance), when the file cannot be read, or
// when no directory is named. It is a warning and never required: dnf skips the repository, so the host stays updatable.
func doctorUpdateRepository(ctx context.Context, deps doctorDeps, timeout time.Duration) (doctorCheck, bool) {
	if deps.reposDir == "" || deps.readFile == nil || deps.repoGet == nil {
		return doctorCheck{}, false
	}
	var repo doctorRepo
	var found bool
	for _, name := range doctorRepoFiles {
		body, err := deps.readFile(filepath.Join(deps.reposDir, name))
		if err != nil {
			continue
		}
		if repo, found = doctorEnabledRepo(body); found {
			break
		}
	}
	if !found {
		return doctorCheck{}, false
	}
	timeout = min(timeout, doctorRepoTimeout)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	address := doctorSafeAddress(repo.baseURL)
	c := doctorCheck{Name: "update-repository", Required: false}
	status, err := deps.repoGet(ctx, repo.baseURL+"/repodata/repomd.xml", repo.username, repo.password, timeout)
	if err == nil && status >= 200 && status < 300 {
		c.Status, c.Detail = "pass", address+" answers"
		return c, true
	}
	answer := "no answer within " + timeout.String()
	if err == nil {
		answer = "HTTP " + strconv.Itoa(status)
	}
	c.Status, c.Detail = "warn", "Olivares update repository unreachable: "+address
	c.Remediation = "its metadata gave " + answer + ": dnf skips it, so OS updates still apply and Olivares updates do not arrive until it answers; check the network and that the repository is published"
	return c, true
}

// doctorRepoGet reads one address and returns its status. The credential, when the repository file has one, goes only
// in the request, never into an error or a report.
func doctorRepoGet(ctx context.Context, rawURL, username, password string, timeout time.Duration) (int, error) {
	// cli-transport-exempt: `olivares doctor` reads the update repository the host's own dnf reads (the public one, or the
	// licensed channel with the credential its repository file holds), not the operator's control plane; it carries no
	// operator token, resolves no endpoint and must not inherit the control-plane transport, its proxies or its headers.
	client := &http.Client{Timeout: timeout}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, err
	}
	if username != "" {
		req.SetBasicAuth(username, password)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, nil
}
