// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package s3content

import (
	"encoding/json"
	"os"
	"strings"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/connectors/internal/awssig"
	"github.com/olivaresai/olivares/sdk"
)

const (
	envAccessKeyID     = "AWS_ACCESS_KEY_ID"
	envSecretAccessKey = "AWS_SECRET_ACCESS_KEY"
	envSessionToken    = "AWS_SESSION_TOKEN"
)

// errCredential says what credential_ref takes, and nothing of what it was given.
var errCredential = &contentsource.PublicError{
	Text: "s3content: credential_ref takes ACCESS_KEY_ID:SECRET_ACCESS_KEY, or JSON with AccessKeyId, SecretAccessKey and, for a temporary one, SessionToken",
}

// credentials returns the keys that sign the requests: access_key_id and secret_access_key,
// or else credential_ref, or else the engine's own AWS environment. The environment is not a
// fallback for a credential_ref that cannot be read: the source would read the bucket as
// someone else and nobody would be told.
func credentials(cfg sdk.Config) (awssig.Creds, error) {
	set := awssig.Creds{
		AKID:   strings.TrimSpace(cfg.Get("access_key_id")),
		Secret: strings.TrimSpace(cfg.Get("secret_access_key")),
		Token:  strings.TrimSpace(cfg.Get("session_token")),
	}
	if ref := strings.TrimSpace(cfg.Get("credential_ref")); ref != "" && set.AKID == "" && set.Secret == "" {
		creds, ok := parseCredential(ref)
		if !ok {
			return awssig.Creds{}, errCredential
		}
		creds.Token = firstNonEmpty(creds.Token, set.Token)
		return creds, nil
	}
	if set.AKID != "" && set.Secret != "" {
		return set, nil // the environment's session token belongs to the environment's keys
	}
	return awssig.Creds{
		AKID:   firstNonEmpty(set.AKID, os.Getenv(envAccessKeyID)),
		Secret: firstNonEmpty(set.Secret, os.Getenv(envSecretAccessKey)),
		Token:  firstNonEmpty(set.Token, os.Getenv(envSessionToken)),
	}, nil
}

func parseCredential(text string) (awssig.Creds, bool) {
	if !strings.HasPrefix(text, "{") {
		akid, secret, _ := strings.Cut(text, ":")
		creds := awssig.Creds{AKID: strings.TrimSpace(akid), Secret: strings.TrimSpace(secret)}
		return creds, creds.AKID != "" && creds.Secret != "" && !strings.ContainsAny(text, " \t\r\n")
	}
	// The names of the AWS CLI, and those of the settings and of an AWS profile.
	var fields struct {
		AKID       string `json:"AccessKeyId"`
		Secret     string `json:"SecretAccessKey"`
		Token      string `json:"SessionToken"`
		SnakeAKID  string `json:"access_key_id"`
		SnakeKey   string `json:"secret_access_key"`
		SnakeToken string `json:"session_token"`
	}
	if json.Unmarshal([]byte(text), &fields) != nil {
		return awssig.Creds{}, false
	}
	creds := awssig.Creds{
		AKID:   firstNonEmpty(fields.AKID, fields.SnakeAKID),
		Secret: firstNonEmpty(fields.Secret, fields.SnakeKey),
		Token:  firstNonEmpty(fields.Token, fields.SnakeToken),
	}
	return creds, creds.AKID != "" && creds.Secret != ""
}
