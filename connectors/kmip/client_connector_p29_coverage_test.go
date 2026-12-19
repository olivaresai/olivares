// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package kmip

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p29StubTransport struct {
	fn func(ctx context.Context, req []byte) ([]byte, error)
}

func (p *p29StubTransport) roundTrip(ctx context.Context, req []byte) ([]byte, error) {
	return p.fn(ctx, req)
}

type p29Sink struct {
	edges []model.EdgeObservation
	err   error
}

func (p *p29Sink) Emit(_ context.Context, obs model.Observation) error {
	if p.err != nil {
		return p.err
	}
	if e, ok := obs.(model.EdgeObservation); ok {
		p.edges = append(p.edges, e)
	}
	return nil
}

func p29ResponseMsg(op uint32, status uint32, reason uint32, reasonMsg string, payload []byte, includePayload bool) []byte {
	var batch []byte
	batch = encEnumeration(batch, tagOperation, op)
	batch = encEnumeration(batch, tagResultStatus, status)
	if reason != 0 {
		batch = encEnumeration(batch, tagResultReason, reason)
	}
	if reasonMsg != "" {
		batch = encTextString(batch, tagResultMessage, reasonMsg)
	}
	if includePayload {
		batch = encStructure(batch, tagResponsePayload, payload)
	}
	var msg []byte
	msg = encStructure(msg, tagResponseHeader, requestHeader())
	msg = encStructure(msg, tagBatchItem, batch)
	return encStructure(nil, tagResponseMessage, msg)
}

func TestDescriptorAndLifecycleP29(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name {
		t.Fatalf("Descriptor().Name = %q, want %q", desc.Name, Name)
	}
	if desc.Type != sdk.TypeSource {
		t.Fatalf("Descriptor().Type = %q, want %q", desc.Type, sdk.TypeSource)
	}
	if desc.APIVersion != sdk.APIVersion {
		t.Fatalf("Descriptor().APIVersion = %q, want %q", desc.APIVersion, sdk.APIVersion)
	}
	seenKeys := make(map[string]bool, len(desc.ConfigFields))
	for _, f := range desc.ConfigFields {
		seenKeys[f.Key] = true
	}
	for _, want := range []string{"endpoint", "tls_ca", "tls_cert", "tls_key", "tls_insecure", "timeout"} {
		if !seenKeys[want] {
			t.Errorf("Descriptor().ConfigFields missing key %q", want)
		}
	}

	if err := s.Open(context.Background(), sdk.Config{}); err == nil || !strings.Contains(err.Error(), "endpoint is required") {
		t.Fatalf("Open(empty) = %v, want endpoint is required error", err)
	}

	// Gather on an unopened source (empty endpoint / nil transport) is a no-op.
	if err := s.Gather(context.Background(), &p29Sink{}); err != nil {
		t.Fatalf("Gather(unopened) = %v, want nil", err)
	}

	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close() = %v, want nil", err)
	}
}

func TestOpenInvalidTLSConfigP29(t *testing.T) {
	s := New()
	err := s.Open(context.Background(), sdk.Config{
		Settings: map[string]string{
			"endpoint": "hsm.local:5696",
			"tls_ca":   "/nonexistent/p29/ca.pem",
		},
	})
	if err == nil {
		t.Fatal("Open with nonexistent tls_ca succeeded, want error")
	}
}

func TestResponseBatchItemErrorsP29(t *testing.T) {
	tests := []struct {
		name    string
		resp    []byte
		wantSub string
	}{
		{
			name:    "truncated header",
			resp:    []byte{0x42, 0x00},
			wantSub: "",
		},
		{
			name:    "wrong root tag",
			resp:    encStructure(nil, tagRequestMessage, nil),
			wantSub: "want ResponseMessage",
		},
		{
			name:    "missing batch item",
			resp:    encStructure(nil, tagResponseMessage, encStructure(nil, tagResponseHeader, requestHeader())),
			wantSub: "no batch item",
		},
		{
			name:    "operation failed with reason and message",
			resp:    p29ResponseMsg(opLocate, 0x00000001, 0x00000003, "permission denied", nil, false),
			wantSub: "permission denied",
		},
		{
			name:    "operation failed status only",
			resp:    p29ResponseMsg(opLocate, 0x00000001, 0, "", nil, false),
			wantSub: "operation failed status=",
		},
		{
			name:    "missing response payload",
			resp:    p29ResponseMsg(opLocate, resultSuccess, 0, "", nil, false),
			wantSub: "no payload",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := responseBatchItem(tt.resp)
			if err == nil {
				t.Fatalf("responseBatchItem() = nil, want error")
			}
			if tt.wantSub != "" && !strings.Contains(err.Error(), tt.wantSub) {
				t.Fatalf("err = %q, want substring %q", err.Error(), tt.wantSub)
			}
		})
	}
}

func TestParseLocateAndGetAttributesP29(t *testing.T) {
	// Locate response with unsorted UIDs and an empty UID (skipped).
	var locPayload []byte
	locPayload = encTextString(locPayload, tagUniqueIdentifier, "uid-z")
	locPayload = encTextString(locPayload, tagUniqueIdentifier, "")
	locPayload = encTextString(locPayload, tagUniqueIdentifier, "uid-a")
	locResp := p29ResponseMsg(opLocate, resultSuccess, 0, "", locPayload, true)

	uids, err := parseLocateResponse(locResp)
	if err != nil {
		t.Fatalf("parseLocateResponse: %v", err)
	}
	if len(uids) != 2 || uids[0] != "uid-a" || uids[1] != "uid-z" {
		t.Fatalf("uids = %v, want [uid-a uid-z]", uids)
	}

	// GetAttributes response with inline attributes (no tagAttributes wrapper).
	var inline []byte
	inline = encEnumeration(inline, tagObjectType, 0x02)       // SymmetricKey
	inline = encEnumeration(inline, tagCryptographicAlg, 0x03) // AES
	inline = encInteger(inline, tagCryptographicLength, 256)
	inline = encEnumeration(inline, tagState, 0x01) // PreActive
	attrResp := p29ResponseMsg(opGetAttributes, resultSuccess, 0, "", inline, true)

	ka, err := parseGetAttributesResponse(attrResp)
	if err != nil {
		t.Fatalf("parseGetAttributesResponse: %v", err)
	}
	want := "type=SymmetricKey;alg=AES;bits=256;state=PreActive"
	if got := ka.descriptor(); got != want {
		t.Fatalf("descriptor() = %q, want %q", got, want)
	}

	// Empty attributes fallback descriptor.
	if got := (keyAttrs{}).descriptor(); got != "kmip.object" {
		t.Fatalf("empty keyAttrs.descriptor() = %q, want kmip.object", got)
	}
}

func TestEnumNamesP29(t *testing.T) {
	objCases := map[uint32]string{
		0x01: "Certificate",
		0x02: "SymmetricKey",
		0x03: "PublicKey",
		0x04: "PrivateKey",
		0x05: "SplitKey",
		0x07: "SecretData",
		0x08: "OpaqueObject",
		0x09: "PGPKey",
		0x0A: "CertificateRequest",
		0x99: tagHex(0x99),
	}
	for code, want := range objCases {
		if got := objectTypeName(code); got != want {
			t.Errorf("objectTypeName(%#x) = %q, want %q", code, got, want)
		}
	}

	algCases := map[uint32]string{
		0x01: "DES",
		0x02: "3DES",
		0x03: "AES",
		0x04: "RSA",
		0x05: "DSA",
		0x06: "ECDSA",
		0x09: "HMAC-SHA256",
		0x0D: "DH",
		0x0E: "ECDH",
		0x1A: "EC",
		0x37: "Ed25519",
		0x38: "Ed448",
		0xFF: tagHex(0xFF),
	}
	for code, want := range algCases {
		if got := cryptoAlgName(code); got != want {
			t.Errorf("cryptoAlgName(%#x) = %q, want %q", code, got, want)
		}
	}

	stateCases := map[uint32]string{
		0x01: "PreActive",
		0x02: "Active",
		0x03: "Deactivated",
		0x04: "Compromised",
		0x05: "Destroyed",
		0x06: "DestroyedCompromised",
		0x77: tagHex(0x77),
	}
	for code, want := range stateCases {
		if got := stateName(code); got != want {
			t.Errorf("stateName(%#x) = %q, want %q", code, got, want)
		}
	}
}

func TestReadMessageP29(t *testing.T) {
	msg := buildLocateRequest()
	got, err := readMessage(bytes.NewReader(msg))
	if err != nil {
		t.Fatalf("readMessage(valid): %v", err)
	}
	if !bytes.Equal(got, msg) {
		t.Fatalf("readMessage bytes mismatch: got %d bytes, want %d", len(got), len(msg))
	}

	// Short header.
	if _, err := readMessage(bytes.NewReader([]byte{0x42, 0x00, 0x78})); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("readMessage(short header) = %v, want ErrUnexpectedEOF", err)
	}

	// Oversized length (> 8 MiB).
	oversized := []byte{0x42, 0x00, 0x7B, 0x01, 0x01, 0x00, 0x00, 0x00}
	if _, err := readMessage(bytes.NewReader(oversized)); err == nil || !strings.Contains(err.Error(), "out of range") {
		t.Fatalf("readMessage(oversized) = %v, want out of range error", err)
	}

	// Truncated body.
	truncated := make([]byte, len(msg)-4)
	copy(truncated, msg)
	if _, err := readMessage(bytes.NewReader(truncated)); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("readMessage(truncated body) = %v, want ErrUnexpectedEOF", err)
	}
}

func TestGatherErrorPathsAndClockP29(t *testing.T) {
	fixedNow := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

	t.Run("locate transport error", func(t *testing.T) {
		wantErr := errors.New("dial refused")
		s := New()
		s.tr = &p29StubTransport{fn: func(_ context.Context, _ []byte) ([]byte, error) {
			return nil, wantErr
		}}
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"endpoint": "hsm.local"}}); err != nil {
			t.Fatal(err)
		}
		if err := s.Gather(context.Background(), &p29Sink{}); !errors.Is(err, wantErr) {
			t.Fatalf("Gather = %v, want %v", err, wantErr)
		}
	})

	t.Run("getAttributes error", func(t *testing.T) {
		wantErr := errors.New("attr read failed")
		calls := 0
		s := New()
		s.tr = &p29StubTransport{fn: func(_ context.Context, _ []byte) ([]byte, error) {
			calls++
			if calls == 1 {
				return p29ResponseMsg(opLocate, resultSuccess, 0, "", encTextString(nil, tagUniqueIdentifier, "k-1"), true), nil
			}
			return nil, wantErr
		}}
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"endpoint": "hsm.local"}}); err != nil {
			t.Fatal(err)
		}
		if err := s.Gather(context.Background(), &p29Sink{}); !errors.Is(err, wantErr) {
			t.Fatalf("Gather = %v, want %v", err, wantErr)
		}
	})

	t.Run("sink emit error and fixed clock", func(t *testing.T) {
		sinkErr := errors.New("sink full")
		calls := 0
		s := New()
		s.now = func() time.Time { return fixedNow }
		s.tr = &p29StubTransport{fn: func(_ context.Context, _ []byte) ([]byte, error) {
			calls++
			if calls == 1 {
				return p29ResponseMsg(opLocate, resultSuccess, 0, "", encTextString(nil, tagUniqueIdentifier, "k-1"), true), nil
			}
			return p29ResponseMsg(opGetAttributes, resultSuccess, 0, "", encStructure(nil, tagAttributes, nil), true), nil
		}}
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"endpoint": "hsm.local"}}); err != nil {
			t.Fatal(err)
		}
		if err := s.Gather(context.Background(), &p29Sink{err: sinkErr}); !errors.Is(err, sinkErr) {
			t.Fatalf("Gather = %v, want %v", err, sinkErr)
		}
	})

	t.Run("context canceled before attributes", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		s := New()
		s.tr = &p29StubTransport{fn: func(_ context.Context, _ []byte) ([]byte, error) {
			cancel()
			return p29ResponseMsg(opLocate, resultSuccess, 0, "", encTextString(nil, tagUniqueIdentifier, "k-1"), true), nil
		}}
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"endpoint": "hsm.local"}}); err != nil {
			t.Fatal(err)
		}
		if err := s.Gather(ctx, &p29Sink{}); !errors.Is(err, context.Canceled) {
			t.Fatalf("Gather = %v, want context.Canceled", err)
		}
	})
}
