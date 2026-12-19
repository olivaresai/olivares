// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package documents

import (
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"

	conversion "github.com/olivaresai/olivares/core/runtime/documents"
	"github.com/olivaresai/olivares/sdk"
)

type p40StubHost struct {
	sdk.Host
	logger *slog.Logger
}

func (h p40StubHost) Logger() *slog.Logger {
	return h.logger
}

func TestModuleMetadataAndLifecycleP40(t *testing.T) {
	t.Parallel()

	m := New()
	desc := m.Descriptor()
	if desc.Name != "olivares.documents" {
		t.Fatalf("Descriptor.Name = %q, want %q", desc.Name, "olivares.documents")
	}
	if desc.Version != "0.1.0" {
		t.Fatalf("Descriptor.Version = %q, want %q", desc.Version, "0.1.0")
	}
	if desc.APIVersion != sdk.APIVersion {
		t.Fatalf("Descriptor.APIVersion = %q, want %q", desc.APIVersion, sdk.APIVersion)
	}
	if desc.Type != sdk.TypeModule {
		t.Fatalf("Descriptor.Type = %q, want %q", desc.Type, sdk.TypeModule)
	}
	if m.APINamespace() != "documents" {
		t.Fatalf("APINamespace() = %q, want %q", m.APINamespace(), "documents")
	}
	if perms := m.Permissions(); perms != nil {
		t.Fatalf("Permissions() = %v, want nil", perms)
	}
	// APIRoutes is an explicit no-op.
	m.APIRoutes(nil)

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := m.Init(t.Context(), p40StubHost{logger: logger}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if m.log != logger {
		t.Fatal("Init did not store host logger")
	}
}

func TestModuleMarkdownDisabledBeforeStartAndAfterStopP40(t *testing.T) {
	t.Parallel()

	m := New()
	const wantErr = "document conversion is disabled in Settings > Modules"

	out, err := m.Markdown(t.Context(), "note.txt", []byte("hello"))
	if err == nil || err.Error() != wantErr || out != nil {
		t.Fatalf("Markdown before Start = (%q, %v), want (nil, %q)", out, err, wantErr)
	}

	if err := m.Start(t.Context()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := m.Stop(t.Context()); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	out, err = m.Markdown(t.Context(), "note.txt", []byte("hello"))
	if err == nil || err.Error() != wantErr || out != nil {
		t.Fatalf("Markdown after Stop = (%q, %v), want (nil, %q)", out, err, wantErr)
	}
}

func TestModuleImageOCRStateMatrixP40(t *testing.T) {
	t.Parallel()

	// Nil OCR callback never enables ImageOCR.
	noCallback := New()
	if noCallback.ImageOCR() {
		t.Fatal("ImageOCR must be false before Start with nil callback")
	}
	if err := noCallback.Start(t.Context()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if noCallback.ImageOCR() {
		t.Fatal("ImageOCR must be false when ocr callback is nil")
	}

	// Dynamic OCR callback reflects endpoint presence only while running.
	cfg := conversion.OCRConfig{}
	m := New(func() conversion.OCRConfig { return cfg })
	cfg.Endpoint = "http://127.0.0.1:8080"
	if m.ImageOCR() {
		t.Fatal("ImageOCR must be false while module is stopped")
	}
	if err := m.Start(t.Context()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if !m.ImageOCR() {
		t.Fatal("ImageOCR must be true when module is started and endpoint is non-empty")
	}
	cfg.Endpoint = ""
	if m.ImageOCR() {
		t.Fatal("ImageOCR must be false when endpoint becomes empty")
	}
	cfg.Endpoint = "http://127.0.0.1:8080"
	if err := m.Stop(t.Context()); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if m.ImageOCR() {
		t.Fatal("ImageOCR must be false after Stop")
	}
}

func TestOCRModuleValidationAndConfigGatingP40(t *testing.T) {
	t.Parallel()

	validModel := "Unlimited-OCR-2@sha256:" + strings.Repeat("a", 64)
	validCfg := conversion.OCRConfig{
		Endpoint: "http://127.0.0.1:11434",
		Model:    validModel,
	}

	ocr := NewOCR(validCfg)
	desc := ocr.Descriptor()
	if desc.Name != "olivares.ocr" || desc.Type != sdk.TypeModule || desc.APIVersion != sdk.APIVersion {
		t.Fatalf("unexpected OCR descriptor: %+v", desc)
	}
	if ocr.APINamespace() != "ocr" {
		t.Fatalf("APINamespace() = %q, want %q", ocr.APINamespace(), "ocr")
	}
	if ocr.Permissions() != nil {
		t.Fatalf("Permissions() = %v, want nil", ocr.Permissions())
	}
	ocr.APIRoutes(nil)

	if err := ocr.Init(t.Context(), nil); err != nil {
		t.Fatalf("Init(validCfg): %v", err)
	}
	if got := ocr.Config(); got != (conversion.OCRConfig{}) {
		t.Fatalf("Config() before Start = %+v, want zero value", got)
	}
	if err := ocr.Start(t.Context()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if got := ocr.Config(); got != validCfg {
		t.Fatalf("Config() while started = %+v, want %+v", got, validCfg)
	}
	if err := ocr.Stop(t.Context()); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if got := ocr.Config(); got != (conversion.OCRConfig{}) {
		t.Fatalf("Config() after Stop = %+v, want zero value", got)
	}

	// Empty config is valid (OCR disabled).
	if err := NewOCR().Init(t.Context(), nil); err != nil {
		t.Fatalf("Init(empty): %v", err)
	}

	// Invalid configs fail Init validation.
	badConfigs := []conversion.OCRConfig{
		{Endpoint: "http://127.0.0.1:11434?x=1", Model: validModel},
		{Endpoint: "http://198.51.100.10:11434", Model: validModel},
		{Endpoint: "http://127.0.0.1:11434", Model: "wrong-model"},
	}
	for _, bc := range badConfigs {
		if err := NewOCR(bc).Init(t.Context(), nil); err == nil {
			t.Errorf("Init(%+v) = nil, want validation error", bc)
		}
	}
}

func TestModulesConcurrentStartStopAndReadsP40(t *testing.T) {
	t.Parallel()

	ocr := NewOCR(conversion.OCRConfig{
		Endpoint: "http://127.0.0.1:9000",
		Model:    "Unlimited-OCR-2@sha256:" + strings.Repeat("b", 64),
	})
	docs := New(ocr.Config)

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := range 25 {
				if (id+j)%2 == 0 {
					_ = ocr.Start(t.Context())
					_ = docs.Start(t.Context())
				} else {
					_ = docs.Stop(t.Context())
					_ = ocr.Stop(t.Context())
				}
				_ = ocr.Config()
				_ = docs.ImageOCR()
			}
		}(i)
	}
	wg.Wait()
}
