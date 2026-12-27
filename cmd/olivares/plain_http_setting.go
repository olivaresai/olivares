// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"fmt"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/envconfig"
)

// envPlainHTTPBehindProxy is --insecure --insecure-allow-public-bind as a setting, for a container behind a proxy that
// terminates TLS: a Compose file or a platform sets it and leaves the command, which the Postgres file also replaces,
// alone.
const envPlainHTTPBehindProxy = "OLIVARES_PLAIN_HTTP_BEHIND_PROXY"

// readPlainHTTPBehindProxy turns TLS off when the setting says a proxy terminates it. --insecure, given with either
// value, decides instead. The proxy's https:// address must be declared: a browser sends the session cookie to no
// other, and it is the address the setup panel and every link show.
func (o *serveOptions) readPlainHTTPBehindProxy(insecureGiven bool, getenv func(string) string) error {
	if insecureGiven {
		return nil
	}
	on, err := (envconfig.Reader{Source: getenv}).Bool(envPlainHTTPBehindProxy, false)
	if err != nil {
		return exitcode.New(exitcode.Refused, fmt.Errorf("%w: set it to true or false", err))
	}
	if !on {
		return nil
	}
	address, _, err := resolvePublicAddr(o.publicURL, o.publicURLSet, getenv)
	if err != nil {
		return err
	}
	if address.Scheme != "https" {
		return exitcode.New(exitcode.Refused, fmt.Errorf("%s is on, so a proxy in front of this server terminates TLS: set %s to the https:// address people open at that proxy", envPlainHTTPBehindProxy, publicURLEnv))
	}
	o.insecure, o.insecureAllowPublic = true, true
	return nil
}
