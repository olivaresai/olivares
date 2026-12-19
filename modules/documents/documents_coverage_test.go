// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package documents

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	conversion "github.com/olivaresai/olivares/core/runtime/documents"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/event"
)

type b8StubHost struct {
	logger *slog.Logger
}

func (s *b8StubHost) Publish(context.Context, event.Event) error { return nil }
func (s *b8StubHost) Subscribe([]event.Type, event.Handler) (func(), error) {
	return func() {}, nil
}
func (s *b8StubHost) Logger() *slog.Logger { return s.logger }
func (s *b8StubHost) Config() sdk.Config   { return sdk.Config{} }

func TestModuleMetadataLifecycleAndImageOCR(t *testing.T) {
	m := New()
	desc := m.Descriptor()
	if desc.Name != "olivares.documents" || desc.Version != "0.1.0" || desc.APIVersion != sdk.APIVersion || desc.Type != sdk.TypeModule {
		t.Fatalf("Descriptor() = %+v", desc)
	}
	if m.APINamespace() != "documents" {
		t.Fatalf("APINamespace() = %q, want %q", m.APINamespace(), "documents")
	}
	if m.Permissions() != nil {
		t.Fatalf("Permissions() = %v, want nil", m.Permissions())
	}
	m.APIRoutes(nil)

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := m.Init(t.Context(), &b8StubHost{logger: logger}); err != nil {
		t.Fatalf("Init() error = %v", err)
	}
	if m.log != logger {
		t.Fatal("Init() did not retain host logger")
	}

	cases := []struct {
		name    string
		ocr     func() conversion.OCRConfig
		started bool
		wantOCR bool
	}{
		{name: "stopped without ocr func", ocr: nil, started: false, wantOCR: false},
		{name: "started without ocr func", ocr: nil, started: true, wantOCR: false},
		{name: "started with empty endpoint", ocr: func() conversion.OCRConfig { return conversion.OCRConfig{} }, started: true, wantOCR: false},
		{name: "stopped with configured endpoint", ocr: func() conversion.OCRConfig { return conversion.OCRConfig{Endpoint: "http://127.0.0.1:8080"} }, started: false, wantOCR: false},
		{name: "started with configured endpoint", ocr: func() conversion.OCRConfig { return conversion.OCRConfig{Endpoint: "http://127.0.0.1:8080"} }, started: true, wantOCR: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var mod *Module
			if tc.ocr != nil {
				mod = New(tc.ocr)
			} else {
				mod = New()
			}
			if tc.started {
				if err := mod.Start(t.Context()); err != nil {
					t.Fatalf("Start() error = %v", err)
				}
			}
			if got := mod.ImageOCR(); got != tc.wantOCR {
				t.Fatalf("ImageOCR() = %v, want %v", got, tc.wantOCR)
			}
		})
	}
}

func TestModuleMarkdownDisabledReturnsError(t *testing.T) {
	m := New()
	if _, err := m.Markdown(t.Context(), "report.pdf", []byte("pdf")); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("Markdown() before Start = %v, want disabled error", err)
	}
	if err := m.Start(t.Context()); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if err := m.Stop(t.Context()); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	if _, err := m.Markdown(t.Context(), "report.pdf", []byte("pdf")); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("Markdown() after Stop = %v, want disabled error", err)
	}
}

func TestOCRModuleMetadataLifecycleAndValidationB8(t *testing.T) {
	validModel := "Unlimited-OCR-2@sha256:" + strings.Repeat("a", 64)

	m := NewOCR()
	desc := m.Descriptor()
	if desc.Name != "olivares.ocr" || desc.Version != "0.1.0" || desc.APIVersion != sdk.APIVersion || desc.Type != sdk.TypeModule {
		t.Fatalf("Descriptor() = %+v", desc)
	}
	if m.APINamespace() != "ocr" {
		t.Fatalf("APINamespace() = %q, want %q", m.APINamespace(), "ocr")
	}
	if m.Permissions() != nil {
		t.Fatalf("Permissions() = %v, want nil", m.Permissions())
	}
	m.APIRoutes(nil)

	cases := []struct {
		name    string
		cfg     conversion.OCRConfig
		wantErr bool
	}{
		{name: "empty config is valid", cfg: conversion.OCRConfig{}},
		{name: "loopback ip with valid digest model", cfg: conversion.OCRConfig{Endpoint: "http://127.0.0.1:9000", Model: validModel}},
		{name: "localhost with valid digest model", cfg: conversion.OCRConfig{Endpoint: "https://localhost:9000", Model: validModel}},
		{name: "remote host rejected", cfg: conversion.OCRConfig{Endpoint: "https://ocr.example.com", Model: validModel}, wantErr: true},
		{name: "query string rejected", cfg: conversion.OCRConfig{Endpoint: "http://127.0.0.1:9000?k=v", Model: validModel}, wantErr: true},
		{name: "invalid model digest rejected", cfg: conversion.OCRConfig{Endpoint: "http://127.0.0.1:9000", Model: "Unlimited-OCR-2@sha256:short"}, wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ocr := NewOCR(tc.cfg)
			err := ocr.Init(t.Context(), &b8StubHost{})
			if tc.wantErr {
				if err == nil {
					t.Fatalf("Init() succeeded for %+v, want error", tc.cfg)
				}
				return
			}
			if err != nil {
				t.Fatalf("Init() unexpected error: %v", err)
			}
			// Before Start, Config() must return zero value to prevent egress.
			if got := ocr.Config(); got != (conversion.OCRConfig{}) {
				t.Fatalf("Config() while stopped = %+v, want zero", got)
			}
			if err := ocr.Start(t.Context()); err != nil {
				t.Fatalf("Start() error = %v", err)
			}
			if got := ocr.Config(); got != tc.cfg {
				t.Fatalf("Config() while started = %+v, want %+v", got, tc.cfg)
			}
			if err := ocr.Stop(t.Context()); err != nil {
				t.Fatalf("Stop() error = %v", err)
			}
			if got := ocr.Config(); got != (conversion.OCRConfig{}) {
				t.Fatalf("Config() after Stop = %+v, want zero", got)
			}
		})
	}
}
