// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package s3content

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/connectors/internal/awssig"
	"github.com/olivaresai/olivares/sdk"
)

// The keys come from one place, and never in silence from the engine's own environment when
// the source was given others.
func TestS3Credentials(t *testing.T) {
	t.Setenv(envAccessKeyID, "ENGINE")
	t.Setenv(envSecretAccessKey, "engine-secret")
	t.Setenv(envSessionToken, "engine-session")
	given := awssig.Creds{AKID: "READER", Secret: "s3cr/et+="}
	temporary := awssig.Creds{AKID: "READER", Secret: "s3cr/et+=", Token: "session"}
	for name, tc := range map[string]struct {
		settings map[string]string
		want     awssig.Creds
	}{
		"a pair":            {map[string]string{"credential_ref": "READER:s3cr/et+="}, given},
		"the AWS CLI's":     {map[string]string{"credential_ref": `{"AccessKeyId":"READER","SecretAccessKey":"s3cr/et+=","SessionToken":"session","Expiration":"2026-12-22T20:00:00Z"}`}, temporary},
		"the settings'":     {map[string]string{"credential_ref": `{"access_key_id":"READER","secret_access_key":"s3cr/et+="}`}, given},
		"a session apart":   {map[string]string{"credential_ref": "READER:s3cr/et+=", "session_token": "session"}, temporary},
		"the two settings":  {map[string]string{"access_key_id": "READER", "secret_access_key": "s3cr/et+=", "credential_ref": "other"}, given},
		"nothing":           {nil, awssig.Creds{AKID: "ENGINE", Secret: "engine-secret", Token: "engine-session"}},
		"the ID alone":      {map[string]string{"access_key_id": "READER"}, awssig.Creds{AKID: "READER", Secret: "engine-secret", Token: "engine-session"}},
		"a secret alone":    {map[string]string{"credential_ref": "s3cr/et+="}, awssig.Creds{}},
		"half a pair":       {map[string]string{"credential_ref": "READER:"}, awssig.Creds{}},
		"another JSON file": {map[string]string{"credential_ref": `{"type":"service_account"}`}, awssig.Creds{}},
		"cut short":         {map[string]string{"credential_ref": `{"AccessKeyId":"READER"`}, awssig.Creds{}},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := credentials(sdk.Config{Settings: tc.settings})
			if refused := tc.want == (awssig.Creds{}); got != tc.want || (err != nil) != refused {
				t.Fatalf("credentials = %+v, %v; want %+v", got, err, tc.want)
			}
			if err != nil && strings.Contains(err.Error(), "s3cr") {
				t.Fatalf("the error quotes the credential: %v", err)
			}
		})
	}
}

// Only a permission to read makes a reader.
func TestS3ReadersAreThoseWhoMayRead(t *testing.T) {
	grant := func(id, permission string) s3Grant {
		return s3Grant{Grantee: s3Grantee{Type: "CanonicalUser", ID: id}, Permission: permission}
	}
	for name, tc := range map[string]struct {
		grants []s3Grant
		want   []string
	}{
		"mixed":   {[]s3Grant{grant("owner", "FULL_CONTROL"), grant("reader", "READ"), grant("auditor", "READ_ACP"), grant("writer", "WRITE")}, []string{"user:owner", "user:reader"}},
		"nobody":  {[]s3Grant{grant("auditor", "READ_ACP")}, []string{contentsource.NoReader}},
		"no list": {nil, nil},
		"a kind of reader not known here": {
			[]s3Grant{{Grantee: s3Grantee{Type: "Role", ID: "auditors"}, Permission: "READ"}}, []string{contentsource.NoReader}},
		"a group without its address": {
			[]s3Grant{{Grantee: s3Grantee{Type: "Group"}, Permission: "READ"}}, []string{contentsource.NoReader}},
		"one known reader of two": {
			[]s3Grant{{Grantee: s3Grantee{Type: "Role", ID: "auditors"}, Permission: "READ"}, grant("reader", "READ")}, []string{"user:reader"}},
	} {
		if got := aclFromPolicy(s3AccessControlPolicy{Grants: tc.grants}); !slices.Equal(got, tc.want) {
			t.Errorf("%s = %q, want %q", name, got, tc.want)
		}
	}
}

// MinIO keeps no list of who may read an object. It answers for every one of them that a user
// it does not name has full control, so the knowledge base's default permissions apply.
// https://github.com/minio/minio/blob/master/cmd/acl-handlers.go
func TestS3StoreThatNamesNobody(t *testing.T) {
	s, cleanup := openLiveS3Source(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.RawQuery {
		case "acl":
			_, _ = w.Write([]byte(`<AccessControlPolicy><Owner></Owner><AccessControlList><Grant><Grantee xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:type="CanonicalUser"><Type>CanonicalUser</Type></Grantee><Permission>FULL_CONTROL</Permission></Grant></AccessControlList></AccessControlPolicy>`))
		case "tagging":
			_, _ = w.Write([]byte(`<Tagging><TagSet></TagSet></Tagging>`))
		default:
			_, _ = w.Write([]byte("words"))
		}
	}))
	defer cleanup()
	if got, err := s.FetchACL(context.Background(), "docs/a.txt"); err != nil || len(got.ACL) != 0 {
		t.Errorf("FetchACL = %+v, %v; want no permissions and no error", got, err)
	}
}

// Cloudflare R2 answers 501 to the requests it does not have.
func TestS3StoreWithoutPermissionsOrTags(t *testing.T) {
	s, cleanup := openLiveS3Source(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" {
			w.WriteHeader(http.StatusNotImplemented)
			return
		}
		if strings.HasSuffix(r.URL.Path, ".png") {
			_, _ = w.Write([]byte("\x89PNG\r\n\x1a\n\x00\x00"))
			return
		}
		_, _ = w.Write([]byte("words"))
	}))
	defer cleanup()
	doc, err := s.Fetch(context.Background(), "docs/a.txt")
	if err != nil || doc.Body != "words" || len(doc.ACL) != 0 || doc.Classification != "" {
		t.Errorf("Fetch = %+v, %v", doc, err)
	}
	if doc, err = s.Fetch(context.Background(), "docs/a.png"); !errors.Is(err, contentsource.ErrSkipDocument) {
		t.Errorf("an image = %q, %v; want a skip", doc.Body, err)
	}
}

// S3 refuses to give an archived object until it is restored.
func TestS3SkipsAnArchivedObject(t *testing.T) {
	code := "InvalidObjectState"
	s, cleanup := openLiveS3Source(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><Error><Code>` + code + `</Code><Message>no</Message></Error>`))
	}))
	defer cleanup()
	if _, err := s.Fetch(context.Background(), "docs/2019.txt"); !errors.Is(err, contentsource.ErrSkipDocument) {
		t.Errorf("an archived object: %v, want a skip", err)
	}
	code = "AccessDenied"
	if _, err := s.Fetch(context.Background(), "docs/2019.txt"); err == nil || errors.Is(err, contentsource.ErrSkipDocument) {
		t.Errorf("an object it may not read: %v, want an error", err)
	}
}

// S3 gives the permissions and the tags of an object apart, and either can be refused. Without
// the permissions the object is still read: who may read it is asked for again on its own.
func TestS3SaysWhichAnswerIsMissing(t *testing.T) {
	for name, tc := range map[string]struct {
		refuse  string
		readers bool // only the readers are unknown
	}{
		"readers": {"acl", true},
		"tags":    {"tagging", false},
		"both":    {"acl tagging", false},
	} {
		t.Run(name, func(t *testing.T) {
			s, cleanup := openLiveS3Source(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch q := r.URL.RawQuery; {
				case q == "":
					_, _ = w.Write([]byte("words"))
				case strings.Contains(tc.refuse, q):
					w.WriteHeader(http.StatusForbidden)
				case q == "tagging":
					_, _ = w.Write([]byte(`<Tagging><TagSet><Tag><Key>classification</Key><Value>secret</Value></Tag></TagSet></Tagging>`))
				default:
					_, _ = w.Write([]byte(`<AccessControlPolicy><AccessControlList><Grant><Grantee><ID>reader</ID></Grantee><Permission>READ</Permission></Grant></AccessControlList></AccessControlPolicy>`))
				}
			}))
			defer cleanup()
			class := ""
			if tc.readers {
				class = "secret"
			}
			got, err := s.FetchACL(context.Background(), "docs/a.txt")
			if !contentsource.Refused(err) || errors.As(err, new(contentsource.ReadersUnknown)) != tc.readers || len(got.ACL) != 0 || got.Classification != class {
				t.Errorf("FetchACL = %+v, %v", got, err)
			}
			doc, err := s.Fetch(context.Background(), "docs/a.txt")
			if (err == nil) != tc.readers || doc.Classification != class || len(doc.ACL) != 0 {
				t.Errorf("Fetch = %+v, %v", doc, err)
			}
			if !tc.readers {
				return
			}
			doc, denied, err := contentsource.FetchWithPermissions(context.Background(), s, "docs/a.txt")
			if err != nil || denied == nil || doc.Body != "words" || !slices.Equal(doc.ACL, []string{contentsource.NoReader}) {
				t.Errorf("FetchWithPermissions = %+v, denied %v, %v; want the object for nobody", doc, denied, err)
			}
		})
	}
}
