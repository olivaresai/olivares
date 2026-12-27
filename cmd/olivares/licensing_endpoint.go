// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/olivaresai/olivares/core/license/activation"
)

// imageLicensingEndpointFile is where an appliance image names the licensing service origin of its channel: the image
// of a candidate channel writes it, so a first `license connect` and `upgrade --enterprise` reach that channel's
// service; a release image and every other install have none and keep defaultEnterpriseEndpoint. --endpoint and the
// origin a data directory recorded at its first connect both outrank it.
const imageLicensingEndpointFile = "/etc/olivares-appliance/licensing-endpoint"

// The test seams of the file: where it is and the uid that must own it (root on a real install).
var (
	licensingEndpointFile  = imageLicensingEndpointFile
	licensingEndpointOwner = 0
)

// Where the licensing origin a run uses came from, as `license connect` reports it (endpoint_source).
const (
	endpointSourceFlag    = "flag"
	endpointSourceStored  = "stored"
	endpointSourceEnv     = "environment"
	endpointSourceImage   = "image-file"
	endpointSourceDefault = "default"
)

// licensingEndpointMaxBytes bounds the read: one origin and its newline.
const licensingEndpointMaxBytes = 512

// defaultLicensingEndpoint is the licensing origin when no --endpoint is given and nothing is recorded: the service
// OLIVARES_LICENSE_SERVICE names, as for `olivares activate`, else the image's file when it exists, else
// defaultEnterpriseEndpoint. A file that exists and is not a root-owned regular file holding
// exactly one https origin is an error naming it: it is never ignored and never replaced by the production default.
func defaultLicensingEndpoint() (origin, source string, err error) {
	if strings.TrimSpace(osGetenv(activation.EnvBaseURL)) != "" {
		if origin, err = activation.BaseURL(osGetenv); err != nil {
			return "", "", err
		}
		return origin, endpointSourceEnv, nil
	}
	origin, found, err := readLicensingEndpointFile(licensingEndpointFile, licensingEndpointOwner)
	if err != nil {
		return "", "", err
	}
	if found {
		return origin, endpointSourceImage, nil
	}
	return defaultEnterpriseEndpoint, endpointSourceDefault, nil
}

// readLicensingEndpointFile reads the origin PATH holds. found is false only when PATH does not exist.
func readLicensingEndpointFile(path string, owner int) (origin string, found bool, err error) {
	refuse := func(format string, args ...any) (string, bool, error) {
		return "", true, fmt.Errorf("%s: %s; fix or remove it, or pass --endpoint", path, fmt.Sprintf(format, args...))
	}
	link, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return refuse("cannot be read: %s", oneLine(err.Error()))
	}
	if !link.Mode().IsRegular() {
		return refuse("is not a regular file (%s)", link.Mode().Type())
	}
	f, err := os.Open(path)
	if err != nil {
		return refuse("cannot be read: %s", oneLine(err.Error()))
	}
	defer func() { _ = f.Close() }()
	// The checks are on the file that was opened: the same file the path named when it was examined, not a symlink
	// put in its place since.
	info, err := f.Stat()
	if err != nil {
		return refuse("cannot be read: %s", oneLine(err.Error()))
	}
	if !os.SameFile(link, info) {
		return refuse("changed while it was read")
	}
	if uid, known := infoOwner(info); !known || uid != owner {
		return refuse("is not owned by root")
	}
	if info.Mode().Perm()&0o022 != 0 {
		return refuse("is writable by its group or by others (mode %04o)", info.Mode().Perm())
	}
	data, err := io.ReadAll(io.LimitReader(f, licensingEndpointMaxBytes+1))
	if err != nil {
		return refuse("cannot be read: %s", oneLine(err.Error()))
	}
	if len(data) > licensingEndpointMaxBytes {
		return refuse("holds more than one origin")
	}
	origin, err = parseLicensingOrigin(string(data))
	if err != nil {
		return refuse("%s", err.Error())
	}
	return origin, true, nil
}

// parseLicensingOrigin accepts exactly `https://host[:port]`, optionally followed by one newline.
func parseLicensingOrigin(text string) (string, error) {
	text = strings.TrimSuffix(text, "\n")
	const want = "does not hold exactly one origin such as https://licenses.example.com (an https scheme and a host, optionally :port, then a newline)"
	for _, r := range text {
		if r <= ' ' || r == 0x7f || r > 0x7e {
			return "", errors.New(want)
		}
	}
	u, err := url.Parse(text)
	if err != nil || u.Scheme != "https" || u.Opaque != "" || u.User != nil || u.Hostname() == "" ||
		u.Path != "" || u.RawPath != "" || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || u.Scheme+"://"+u.Host != text {
		return "", errors.New(want)
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != p {
			return "", errors.New(want)
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return "", errors.New(want)
	}
	return text, nil
}

// oneLine keeps an error on one line.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
