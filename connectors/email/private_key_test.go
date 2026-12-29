// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package email

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/connectors/internal/keyguard"
	"github.com/olivaresai/olivares/sdk"
)

// The DKIM key is a private key and stays here; the SMTP password is sent, so it is never one.
func TestTheSMTPPasswordIsNeverAPrivateKey(t *testing.T) {
	err := New().Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgSMTPHost: "smtp.example.com", cfgFrom: "alerts@example.com",
		cfgSMTPUsername: "user", cfgSMTPPassword: pemPKCS1(genKey(t)),
	}})
	if !errors.Is(err, keyguard.ErrPrivateKey) {
		t.Fatalf("Open with a private key as the SMTP password = %v, want %v", err, keyguard.ErrPrivateKey)
	}
}
