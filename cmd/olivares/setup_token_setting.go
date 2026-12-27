// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/secure"
)

// envSetupToken and envSetupTokenFile hold the one-time setup token a deployment chooses, for the
// platforms that generate a value and show it to the person who installs, who then never looks for a
// token in the server's log. The file is a Compose or Kubernetes secret.
const (
	envSetupToken     = "OLIVARES_SETUP_TOKEN"
	envSetupTokenFile = "OLIVARES_SETUP_TOKEN_FILE"
)

// useChosenSetupToken puts the deployment's setup token in force and returns the setting that holds
// it, or "" when none does or an account exists: setup is over then, and neither setting is read. A
// token this start cannot use refuses the start, because the person who installs has no other one.
// No message holds the token.
func useChosenSetupToken(ctx context.Context, eng *engine, getenv func(string) string) (setting string, err error) {
	token, file := strings.TrimSpace(getenv(envSetupToken)), strings.TrimSpace(getenv(envSetupTokenFile))
	if token == "" && file == "" {
		return "", nil
	}
	if has, err := eng.authr.HasAnyUser(ctx); err != nil || has {
		return "", err
	}
	setting = envSetupToken
	if file != "" {
		if token != "" {
			return "", exitcode.New(exitcode.Refused, fmt.Errorf("%s and %s are both set: leave the setup token in one of them", envSetupToken, envSetupTokenFile))
		}
		setting = envSetupTokenFile
		raw, err := readMountedSecret(file, 4<<10)
		if err != nil {
			return "", exitcode.New(exitcode.Refused, fmt.Errorf("read the setup token named by %s: %w", envSetupTokenFile, err))
		}
		token = strings.TrimSpace(string(raw))
	}
	err = eng.setupTok.Choose(token)
	if errors.Is(err, secure.ErrSetupTokenGuessable) {
		return "", exitcode.New(exitcode.Refused, fmt.Errorf("%s: %w. Set at least 32 random characters, for example the output of `openssl rand -hex 32`, or leave it empty and the server makes a token and prints it in its log", setting, err))
	}
	if err != nil {
		return "", fmt.Errorf("store the setup token of %s: %w", setting, err)
	}
	return setting, nil
}
