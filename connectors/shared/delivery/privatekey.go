// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package delivery

import (
	"net/http"

	"github.com/olivaresai/olivares/connectors/internal/keyguard"
)

// IsPrivateKey reports whether credential is or holds a private key. It is for a credential
// that is not sent in a header or in the URL, where GuardClient does not see it.
func IsPrivateKey(credential string) bool { return keyguard.IsPrivateKey(credential) }

// GuardClient returns a copy of c that refuses a request carrying a private key in a header,
// in the URL or as the client secret of a sign-in form. It is for the engine's own clients,
// which core builds without importing a connector.
func GuardClient(c *http.Client) *http.Client {
	guarded := *c
	guarded.Transport = keyguard.Transport(c.Transport)
	return &guarded
}
