// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDoctorEnabledRepoTable(t *testing.T) {
	cases := []struct {
		name     string
		body     string
		wantOK   bool
		wantRepo doctorRepo
	}{
		{
			name:   "empty file",
			body:   "",
			wantOK: false,
		},
		{
			name:   "non-olivares section ignored",
			body:   "[fedora]\nbaseurl=https://mirror.example.test/fedora\nenabled=1\n",
			wantOK: false,
		},
		{
			name:   "disabled olivares section ignored",
			body:   "[olivares]\nbaseurl=https://repo.example.test/rpm/\nenabled=0\n",
			wantOK: false,
		},
		{
			name:   "baseurl with dnf variable skipped",
			body:   "[olivares]\nbaseurl=https://repo.example.test/$releasever/$basearch\nenabled=1\n",
			wantOK: false,
		},
		{
			name:   "non-http scheme rejected",
			body:   "[olivares]\nbaseurl=ftp://repo.example.test/rpm\nenabled=1\n",
			wantOK: false,
		},
		{
			name:   "missing host rejected",
			body:   "[olivares]\nbaseurl=https:///local/path\nenabled=1\n",
			wantOK: false,
		},
		{
			name: "enabled section with comments and trailing slash",
			body: strings.Join([]string{
				"# comment line",
				"; semicolon comment",
				"[olivares-community]",
				"name = Olivares AI Community",
				"baseurl = https://repo.example.test/el9/x86_64/ , https://backup.example.test/el9",
				"enabled = 1",
			}, "\n"),
			wantOK:   true,
			wantRepo: doctorRepo{baseURL: "https://repo.example.test/el9/x86_64"},
		},
		{
			name: "entitled section with credentials after disabled section",
			body: strings.Join([]string{
				"[olivares-old]",
				"baseurl=https://old.example.test/rpm",
				"enabled=false",
				"",
				"[olivares-entitled]",
				"baseurl=http://entitled.example.test/rpm/",
				"username=license-user",
				"password=test-pass-value",
			}, "\n"),
			wantOK: true,
			wantRepo: doctorRepo{
				baseURL:  "http://entitled.example.test/rpm",
				username: "license-user",
				password: "test-pass-value",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := doctorEnabledRepo([]byte(tc.body))
			if ok != tc.wantOK {
				t.Fatalf("doctorEnabledRepo() ok = %v, want %v (repo=%+v)", ok, tc.wantOK, got)
			}
			if got != tc.wantRepo {
				t.Fatalf("doctorEnabledRepo() = %+v, want %+v", got, tc.wantRepo)
			}
		})
	}
}

func TestDoctorUpdateRepositoryTable(t *testing.T) {
	entitledPath := filepath.Join("/etc/yum.repos.d", "olivares-entitled.repo")
	publicPath := filepath.Join("/etc/yum.repos.d", "olivares.repo")

	cases := []struct {
		name           string
		deps           doctorDeps
		timeout        time.Duration
		wantOK         bool
		wantStatus     string
		wantDetailPart string
		wantRemPart    string
	}{
		{
			name:    "missing deps returns false",
			deps:    doctorDeps{},
			timeout: 2 * time.Second,
			wantOK:  false,
		},
		{
			name: "no repository files present",
			deps: doctorDeps{
				reposDir: "/etc/yum.repos.d",
				readFile: func(string) ([]byte, error) { return nil, fs.ErrNotExist },
				repoGet: func(context.Context, string, string, string, time.Duration) (int, error) {
					t.Fatal("repoGet should not be called when no repo file exists")
					return 0, nil
				},
			},
			timeout: 2 * time.Second,
			wantOK:  false,
		},
		{
			name: "entitled repo preferred and answers 200",
			deps: doctorDeps{
				reposDir: "/etc/yum.repos.d",
				readFile: func(p string) ([]byte, error) {
					switch p {
					case entitledPath:
						return []byte("[olivares-entitled]\nbaseurl=https://entitled.example.test/rpm\nusername=u1\npassword=p1\n"), nil
					case publicPath:
						return []byte("[olivares]\nbaseurl=https://public.example.test/rpm\n"), nil
					default:
						return nil, fs.ErrNotExist
					}
				},
				repoGet: func(_ context.Context, rawURL, user, pass string, timeout time.Duration) (int, error) {
					if rawURL != "https://entitled.example.test/rpm/repodata/repomd.xml" {
						t.Errorf("unexpected URL: %q", rawURL)
					}
					if user != "u1" || pass != "p1" {
						t.Errorf("unexpected credentials: %q / %q", user, pass)
					}
					if timeout != doctorRepoTimeout {
						t.Errorf("timeout = %v, want capped %v", timeout, doctorRepoTimeout)
					}
					return http.StatusOK, nil
				},
			},
			timeout:        30 * time.Second,
			wantOK:         true,
			wantStatus:     "pass",
			wantDetailPart: "https://entitled.example.test/rpm answers",
		},
		{
			name: "public repo HTTP 503 warns with status",
			deps: doctorDeps{
				reposDir: "/etc/yum.repos.d",
				readFile: func(p string) ([]byte, error) {
					if p == publicPath {
						return []byte("[olivares]\nbaseurl=https://public.example.test/rpm\n"), nil
					}
					return nil, fs.ErrNotExist
				},
				repoGet: func(context.Context, string, string, string, time.Duration) (int, error) {
					return http.StatusServiceUnavailable, nil
				},
			},
			timeout:        2 * time.Second,
			wantOK:         true,
			wantStatus:     "warn",
			wantDetailPart: "unreachable: https://public.example.test/rpm",
			wantRemPart:    "HTTP 503",
		},
		{
			name: "transport error warns with timeout",
			deps: doctorDeps{
				reposDir: "/etc/yum.repos.d",
				readFile: func(p string) ([]byte, error) {
					if p == publicPath {
						return []byte("[olivares]\nbaseurl=https://public.example.test/rpm\n"), nil
					}
					return nil, fs.ErrNotExist
				},
				repoGet: func(context.Context, string, string, string, time.Duration) (int, error) {
					return 0, errors.New("connection refused")
				},
			},
			timeout:        2 * time.Second,
			wantOK:         true,
			wantStatus:     "warn",
			wantDetailPart: "unreachable: https://public.example.test/rpm",
			wantRemPart:    "no answer within 2s",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			check, ok := doctorUpdateRepository(context.Background(), tc.deps, tc.timeout)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v (check=%+v)", ok, tc.wantOK, check)
			}
			if !ok {
				return
			}
			if check.Name != "update-repository" || check.Required {
				t.Errorf("unexpected check metadata: %+v", check)
			}
			if check.Status != tc.wantStatus {
				t.Errorf("Status = %q, want %q", check.Status, tc.wantStatus)
			}
			if tc.wantDetailPart != "" && !strings.Contains(check.Detail, tc.wantDetailPart) {
				t.Errorf("Detail = %q, want substring %q", check.Detail, tc.wantDetailPart)
			}
			if tc.wantRemPart != "" && !strings.Contains(check.Remediation, tc.wantRemPart) {
				t.Errorf("Remediation = %q, want substring %q", check.Remediation, tc.wantRemPart)
			}
		})
	}
}

func TestDoctorRepoGetTable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/public":
			if _, _, ok := r.BasicAuth(); ok {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("<repomd/>"))
		case "/auth":
			u, p, ok := r.BasicAuth()
			if !ok || u != "entitled" || p != "secret-pass" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cases := []struct {
		name       string
		url        string
		user       string
		pass       string
		wantStatus int
		wantErr    bool
	}{
		{
			name:       "public 200 without auth",
			url:        srv.URL + "/public",
			wantStatus: http.StatusOK,
		},
		{
			name:       "basic auth 200",
			url:        srv.URL + "/auth",
			user:       "entitled",
			pass:       "secret-pass",
			wantStatus: http.StatusOK,
		},
		{
			name:       "missing path 404",
			url:        srv.URL + "/missing",
			wantStatus: http.StatusNotFound,
		},
		{
			name:    "invalid url fails",
			url:     "://bad-url",
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, err := doctorRepoGet(context.Background(), tc.url, tc.user, tc.pass, 2*time.Second)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if !tc.wantErr && status != tc.wantStatus {
				t.Fatalf("status = %d, want %d", status, tc.wantStatus)
			}
		})
	}
}
