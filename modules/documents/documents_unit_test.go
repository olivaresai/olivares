// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package documents

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	conversion "github.com/olivaresai/olivares/core/runtime/documents"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/event"
)

type stubHost struct {
	logger *slog.Logger
}

func (stubHost) Publish(context.Context, event.Event) error { return nil }
func (stubHost) Subscribe([]event.Type, event.Handler) (func(), error) {
	return func() {}, nil
}
func (h stubHost) Logger() *slog.Logger { return h.logger }
func (stubHost) Config() sdk.Config     { return sdk.Config{} }

func validTestOCRConfig() conversion.OCRConfig {
	return conversion.OCRConfig{
		Endpoint: "http://127.0.0.1:8080",
		Model:    "Unlimited-OCR-2@sha256:" + strings.Repeat("a", 64),
	}
}

func TestModuleMetadataAndDisabledRefusal(t *testing.T) {
	m := New()
	desc := m.Descriptor()
	if desc.Name != "olivares.documents" || desc.Version != "0.1.0" || desc.APIVersion != sdk.APIVersion || desc.Type != sdk.TypeModule {
		t.Fatalf("unexpected Descriptor: %+v", desc)
	}
	if desc.Title == "" || desc.Description == "" {
		t.Fatalf("Descriptor missing Title or Description: %+v", desc)
	}
	if got := m.APINamespace(); got != "documents" {
		t.Fatalf("APINamespace() = %q, want documents", got)
	}
	if perms := m.Permissions(); perms != nil {
		t.Fatalf("Permissions() = %v, want nil", perms)
	}
	m.APIRoutes(nil)

	// Before Start: disabled module must refuse conversion without invoking Python.
	if _, err := m.Markdown(context.Background(), "report.pdf", []byte("%PDF-1.4")); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("Markdown before Start = %v, want disabled error", err)
	}

	// After Start then Stop: disabled again.
	if err := m.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := m.Stop(context.Background()); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if _, err := m.Markdown(context.Background(), "report.pdf", []byte("%PDF-1.4")); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("Markdown after Stop = %v, want disabled error", err)
	}
}

func TestModuleMarkdownValidationBoundsAndLogging(t *testing.T) {
	var logs bytes.Buffer
	m := New()
	if err := m.Init(context.Background(), stubHost{
		logger: slog.New(slog.NewTextHandler(&logs, nil)),
	}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := m.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = m.Stop(context.Background()) })

	// Unsupported extension is refused in pure Go before any external helper runs.
	if _, err := m.Markdown(context.Background(), "payload.exe", []byte("MZ")); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("unsupported extension err = %v, want not supported", err)
	}
	if !strings.Contains(logs.String(), "result=refused") || !strings.Contains(logs.String(), "format=.exe") {
		t.Fatalf("expected refusal audit log, got %q", logs.String())
	}

	// Empty input bytes are refused in pure Go.
	if _, err := m.Markdown(context.Background(), "empty.pdf", nil); err == nil || !strings.Contains(err.Error(), "between 1 and") {
		t.Fatalf("empty document err = %v, want byte-bounds error", err)
	}
}

func TestModuleImageOCRToggle(t *testing.T) {
	// Without an OCR callback, ImageOCR is always false.
	plain := New()
	if plain.ImageOCR() {
		t.Fatal("ImageOCR() = true before Start with no OCR callback")
	}
	if err := plain.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if plain.ImageOCR() {
		t.Fatal("ImageOCR() = true with no OCR callback")
	}

	// With OCRModule wired, ImageOCR is true ONLY when both modules are running.
	ocr := NewOCR(validTestOCRConfig())
	docs := New(ocr.Config)

	if docs.ImageOCR() {
		t.Fatal("ImageOCR() = true while both modules stopped")
	}
	if err := docs.Start(context.Background()); err != nil {
		t.Fatalf("docs.Start: %v", err)
	}
	if docs.ImageOCR() {
		t.Fatal("ImageOCR() = true while OCRModule is stopped")
	}
	if err := ocr.Start(context.Background()); err != nil {
		t.Fatalf("ocr.Start: %v", err)
	}
	if !docs.ImageOCR() {
		t.Fatal("ImageOCR() = false while both Documents and OCRModule are running")
	}
	if err := ocr.Stop(context.Background()); err != nil {
		t.Fatalf("ocr.Stop: %v", err)
	}
	if docs.ImageOCR() {
		t.Fatal("ImageOCR() = true after OCRModule stopped")
	}
	if err := ocr.Start(context.Background()); err != nil {
		t.Fatalf("ocr.Start: %v", err)
	}
	if err := docs.Stop(context.Background()); err != nil {
		t.Fatalf("docs.Stop: %v", err)
	}
	if docs.ImageOCR() {
		t.Fatal("ImageOCR() = true after Documents stopped")
	}
}

func TestOCRModuleMetadataLifecycleAndValidation(t *testing.T) {
	cfg := validTestOCRConfig()
	ocr := NewOCR(cfg)

	desc := ocr.Descriptor()
	if desc.Name != "olivares.ocr" || desc.Version != "0.1.0" || desc.APIVersion != sdk.APIVersion || desc.Type != sdk.TypeModule {
		t.Fatalf("unexpected OCR Descriptor: %+v", desc)
	}
	if got := ocr.APINamespace(); got != "ocr" {
		t.Fatalf("APINamespace() = %q, want ocr", got)
	}
	if perms := ocr.Permissions(); perms != nil {
		t.Fatalf("Permissions() = %v, want nil", perms)
	}
	ocr.APIRoutes(nil)

	if err := ocr.Init(context.Background(), nil); err != nil {
		t.Fatalf("Init valid config: %v", err)
	}
	if got := ocr.Config(); got != (conversion.OCRConfig{}) {
		t.Fatalf("Config() before Start = %+v, want empty", got)
	}
	if err := ocr.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if got := ocr.Config(); got != cfg {
		t.Fatalf("Config() while running = %+v, want %+v", got, cfg)
	}
	if err := ocr.Stop(context.Background()); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if got := ocr.Config(); got != (conversion.OCRConfig{}) {
		t.Fatalf("Config() after Stop = %+v, want empty", got)
	}

	// Empty OCRModule config is valid (OCR disabled).
	emptyOCR := NewOCR()
	if err := emptyOCR.Init(context.Background(), nil); err != nil {
		t.Fatalf("Init empty config: %v", err)
	}

	invalidConfigs := []struct {
		name string
		cfg  conversion.OCRConfig
	}{
		{
			name: "remote host refused",
			cfg:  conversion.OCRConfig{Endpoint: "https://ocr.example.com", Model: cfg.Model},
		},
		{
			name: "credentials in URL refused",
			cfg:  conversion.OCRConfig{Endpoint: "http://user:pass@127.0.0.1:8080", Model: cfg.Model},
		},
		{
			name: "query string refused",
			cfg:  conversion.OCRConfig{Endpoint: "http://127.0.0.1:8080?x=1", Model: cfg.Model},
		},
		{
			name: "non-http scheme refused",
			cfg:  conversion.OCRConfig{Endpoint: "ftp://127.0.0.1:8080", Model: cfg.Model},
		},
		{
			name: "missing model digest refused",
			cfg:  conversion.OCRConfig{Endpoint: "http://127.0.0.1:8080", Model: "Unlimited-OCR-2"},
		},
		{
			name: "uppercase hex digest refused",
			cfg:  conversion.OCRConfig{Endpoint: "http://127.0.0.1:8080", Model: "Unlimited-OCR-2@sha256:" + strings.Repeat("A", 64)},
		},
	}
	for _, tc := range invalidConfigs {
		t.Run(tc.name, func(t *testing.T) {
			if err := NewOCR(tc.cfg).Init(context.Background(), nil); err == nil {
				t.Fatalf("expected Init error for %+v", tc.cfg)
			}
		})
	}
}

func TestModuleUnavailableReasonMatchesRuntimeAvailability(t *testing.T) {
	m := New()
	if conversion.Available() {
		if got := m.UnavailableReason(); got != "" {
			t.Fatalf("UnavailableReason() = %q, want empty when converter is installed", got)
		}
		if got := m.UnavailableCode(); got != "" {
			t.Fatalf("UnavailableCode() = %q, want empty when converter is installed", got)
		}
		return
	}
	got := m.UnavailableReason()
	if got != conversion.UnavailableReason() {
		t.Fatalf("UnavailableReason() = %q, want %q", got, conversion.UnavailableReason())
	}
	code := m.UnavailableCode()
	if code != conversion.UnavailableCode() || code == "" {
		t.Fatalf("UnavailableCode() = %q, want non-empty %q", code, conversion.UnavailableCode())
	}
}
