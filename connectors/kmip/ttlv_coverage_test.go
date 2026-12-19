// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package kmip

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type stubTransport struct {
	fn func(ctx context.Context, req []byte) ([]byte, error)
}

func (s *stubTransport) roundTrip(ctx context.Context, req []byte) ([]byte, error) {
	return s.fn(ctx, req)
}

type errSink struct {
	err error
}

func (e *errSink) Emit(context.Context, model.Observation) error { return e.err }

func encUint64(tag uint32, typ byte, v uint64) []byte {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], v)
	return encode(nil, tag, typ, b[:])
}

func TestTTLVDecodeAllTypesAndErrorsCoverage(t *testing.T) {
	tests := []struct {
		name    string
		wire    []byte
		wantErr error
		check   func(t *testing.T, it item)
	}{
		{
			name: "negative integer sign-extends",
			wire: encInteger(nil, tagCryptographicLength, -42),
			check: func(t *testing.T, it item) {
				if it.i != -42 {
					t.Errorf("i = %d, want -42", it.i)
				}
			},
		},
		{
			name: "long integer",
			wire: encUint64(tagCryptographicLength, typeLongInteger, 9876543210),
			check: func(t *testing.T, it item) {
				if it.i != 9876543210 {
					t.Errorf("i = %d, want 9876543210", it.i)
				}
			},
		},
		{
			name: "date time",
			wire: encUint64(tagCryptographicLength, typeDateTime, 1700000000),
			check: func(t *testing.T, it item) {
				if it.i != 1700000000 {
					t.Errorf("i = %d, want 1700000000", it.i)
				}
			},
		},
		{
			name: "interval",
			wire: encUint64(tagCryptographicLength, typeInterval, 3600),
			check: func(t *testing.T, it item) {
				if it.i != 3600 {
					t.Errorf("i = %d, want 3600", it.i)
				}
			},
		},
		{
			name: "boolean true",
			wire: encUint64(tagState, typeBoolean, 1),
			check: func(t *testing.T, it item) {
				if !it.b {
					t.Error("b = false, want true")
				}
			},
		},
		{
			name: "boolean false",
			wire: encUint64(tagState, typeBoolean, 0),
			check: func(t *testing.T, it item) {
				if it.b {
					t.Error("b = true, want false")
				}
			},
		},
		{
			name: "text string exact 8-byte multiple",
			wire: encTextString(nil, tagUniqueIdentifier, "12345678"),
			check: func(t *testing.T, it item) {
				if it.s != "12345678" {
					t.Errorf("s = %q, want 12345678", it.s)
				}
			},
		},
		{
			name: "byte string",
			wire: encode(nil, tagUniqueIdentifier, typeByteString, []byte{0xDE, 0xAD, 0xBE, 0xEF}),
			check: func(t *testing.T, it item) {
				if !bytes.Equal(it.raw, []byte{0xDE, 0xAD, 0xBE, 0xEF}) {
					t.Errorf("raw = %x, want deadbeef", it.raw)
				}
			},
		},
		{
			name: "big integer",
			wire: encode(nil, tagUniqueIdentifier, typeBigInteger, []byte{0x01, 0x02}),
			check: func(t *testing.T, it item) {
				if !bytes.Equal(it.raw, []byte{0x01, 0x02}) {
					t.Errorf("raw = %x, want 0102", it.raw)
				}
			},
		},
		{
			name: "unknown type preserved as raw",
			wire: encode(nil, tagUniqueIdentifier, 0x7F, []byte{0xAA, 0xBB}),
			check: func(t *testing.T, it item) {
				if !bytes.Equal(it.raw, []byte{0xAA, 0xBB}) {
					t.Errorf("raw = %x, want aabb", it.raw)
				}
			},
		},
		{
			name:    "header shorter than 8 bytes",
			wire:    []byte{0x42, 0x00, 0x6A},
			wantErr: errTruncated,
		},
		{
			name:    "payload truncated",
			wire:    []byte{0x42, 0x00, 0x6A, typeTextString, 0x00, 0x00, 0x00, 0x10, 'a', 'b'},
			wantErr: errTruncated,
		},
		{
			name:    "integer length < 4",
			wire:    encode(nil, tagCryptographicLength, typeInteger, []byte{0x01, 0x02}),
			wantErr: errTruncated,
		},
		{
			name:    "long integer length < 8",
			wire:    encode(nil, tagCryptographicLength, typeLongInteger, []byte{0x01, 0x02, 0x03, 0x04}),
			wantErr: errTruncated,
		},
		{
			name:    "boolean length < 8",
			wire:    encode(nil, tagState, typeBoolean, []byte{0x01}),
			wantErr: errTruncated,
		},
		{
			name:    "structure with truncated child",
			wire:    encStructure(nil, tagAttributes, []byte{0x42, 0x00, 0x6A}),
			wantErr: errTruncated,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			it, _, err := decode(tc.wire)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("decode err = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("decode unexpected err: %v", err)
			}
			if tc.check != nil {
				tc.check(t, it)
			}
		})
	}
}

func TestItemHelpersAndTagHexCoverage(t *testing.T) {
	parent := item{
		tag: tagAttributes,
		typ: typeStructure,
		children: []item{
			{tag: tagObjectType, typ: typeEnumeration, u: 0x02},
			{tag: tagUniqueIdentifier, typ: typeTextString, s: "u1"},
			{tag: tagUniqueIdentifier, typ: typeTextString, s: "u2"},
		},
	}
	if _, ok := parent.find(tagState); ok {
		t.Error("find missing tag = true, want false")
	}
	all := parent.findAll(tagUniqueIdentifier)
	if len(all) != 2 || all[0].s != "u1" || all[1].s != "u2" {
		t.Errorf("findAll = %+v, want [u1 u2]", all)
	}
	if txt, ok := parent.firstText(); !ok || txt != "u1" {
		t.Errorf("firstText = (%q, %v), want (u1, true)", txt, ok)
	}
	if _, ok := (item{children: []item{{typ: typeInteger}}}).firstText(); ok {
		t.Error("firstText without text child = true, want false")
	}
	if got := tagHex(tagProtocolVersion); got != "0x420069" {
		t.Errorf("tagHex = %q, want 0x420069", got)
	}
}

func TestEnumNameTablesCoverage(t *testing.T) {
	objTests := []struct {
		code uint32
		want string
	}{
		{0x01, "Certificate"},
		{0x02, "SymmetricKey"},
		{0x03, "PublicKey"},
		{0x04, "PrivateKey"},
		{0x05, "SplitKey"},
		{0x07, "SecretData"},
		{0x08, "OpaqueObject"},
		{0x09, "PGPKey"},
		{0x0A, "CertificateRequest"},
		{0x99, "0x000099"},
	}
	for _, tc := range objTests {
		if got := objectTypeName(tc.code); got != tc.want {
			t.Errorf("objectTypeName(%#x) = %q, want %q", tc.code, got, tc.want)
		}
	}

	algTests := []struct {
		code uint32
		want string
	}{
		{0x01, "DES"},
		{0x02, "3DES"},
		{0x03, "AES"},
		{0x04, "RSA"},
		{0x05, "DSA"},
		{0x06, "ECDSA"},
		{0x09, "HMAC-SHA256"},
		{0x0D, "DH"},
		{0x0E, "ECDH"},
		{0x1A, "EC"},
		{0x37, "Ed25519"},
		{0x38, "Ed448"},
		{0xFF, "0x0000FF"},
	}
	for _, tc := range algTests {
		if got := cryptoAlgName(tc.code); got != tc.want {
			t.Errorf("cryptoAlgName(%#x) = %q, want %q", tc.code, got, tc.want)
		}
	}

	stateTests := []struct {
		code uint32
		want string
	}{
		{0x01, "PreActive"},
		{0x02, "Active"},
		{0x03, "Deactivated"},
		{0x04, "Compromised"},
		{0x05, "Destroyed"},
		{0x06, "DestroyedCompromised"},
		{0x77, "0x000077"},
	}
	for _, tc := range stateTests {
		if got := stateName(tc.code); got != tc.want {
			t.Errorf("stateName(%#x) = %q, want %q", tc.code, got, tc.want)
		}
	}
}

func TestKeyAttrsDescriptorAndResponseErrorsCoverage(t *testing.T) {
	if got := (keyAttrs{}).descriptor(); got != "kmip.object" {
		t.Errorf("empty descriptor = %q, want kmip.object", got)
	}
	partial := keyAttrs{objectType: "SymmetricKey", algorithm: "AES", length: 256}
	if got := partial.descriptor(); got != "type=SymmetricKey;alg=AES;bits=256" {
		t.Errorf("partial descriptor = %q", got)
	}

	// responseBatchItem error paths.
	wrongRoot := encStructure(nil, tagRequestMessage, nil)
	noBatch := encStructure(nil, tagResponseMessage, nil)

	var failedBatch []byte
	failedBatch = encEnumeration(failedBatch, tagResultStatus, resultOperationFailed)
	failedBatch = encEnumeration(failedBatch, tagResultReason, 0x00000001)
	failedBatch = encTextString(failedBatch, tagResultMessage, "not found")
	failedResp := encStructure(nil, tagResponseMessage, encStructure(nil, tagBatchItem, failedBatch))

	noPayloadBatch := encEnumeration(nil, tagResultStatus, resultSuccess)
	noPayloadResp := encStructure(nil, tagResponseMessage, encStructure(nil, tagBatchItem, noPayloadBatch))

	for _, tc := range []struct {
		name string
		wire []byte
	}{
		{"truncated", []byte{0x42}},
		{"wrong root tag", wrongRoot},
		{"no batch item", noBatch},
		{"failed status", failedResp},
		{"no response payload", noPayloadResp},
	} {
		t.Run("batch_err/"+tc.name, func(t *testing.T) {
			if _, err := responseBatchItem(tc.wire); err == nil {
				t.Fatalf("responseBatchItem(%s) = nil, want error", tc.name)
			}
		})
	}

	// parseLocateResponse sorts UIDs and skips empty strings.
	var locPayload []byte
	locPayload = encTextString(locPayload, tagUniqueIdentifier, "z-key")
	locPayload = encTextString(locPayload, tagUniqueIdentifier, "")
	locPayload = encTextString(locPayload, tagUniqueIdentifier, "a-key")
	locBatch := encEnumeration(nil, tagResultStatus, resultSuccess)
	locBatch = encStructure(locBatch, tagResponsePayload, locPayload)
	locResp := encStructure(nil, tagResponseMessage, encStructure(nil, tagBatchItem, locBatch))
	uids, err := parseLocateResponse(locResp)
	if err != nil {
		t.Fatalf("parseLocateResponse: %v", err)
	}
	if len(uids) != 2 || uids[0] != "a-key" || uids[1] != "z-key" {
		t.Fatalf("uids = %v, want [a-key z-key]", uids)
	}

	// parseGetAttributesResponse handles inlined attributes (no tagAttributes wrapper).
	var inlined []byte
	inlined = encEnumeration(inlined, tagObjectType, 0x02)
	inlined = encEnumeration(inlined, tagCryptographicAlg, 0x03)
	inlined = encInteger(inlined, tagCryptographicLength, 256)
	inlined = encEnumeration(inlined, tagState, 0x01)
	inBatch := encEnumeration(nil, tagResultStatus, resultSuccess)
	inBatch = encStructure(inBatch, tagResponsePayload, inlined)
	inResp := encStructure(nil, tagResponseMessage, encStructure(nil, tagBatchItem, inBatch))
	ka, err := parseGetAttributesResponse(inResp)
	if err != nil {
		t.Fatalf("parseGetAttributesResponse inlined: %v", err)
	}
	if ka.objectType != "SymmetricKey" || ka.algorithm != "AES" || ka.length != 256 || ka.state != "PreActive" {
		t.Errorf("unexpected inlined attrs: %+v", ka)
	}
}

func TestReadMessageAndSourceLifecycleCoverage(t *testing.T) {
	valid := encInteger(nil, tagBatchCount, 1)
	got, err := readMessage(bytes.NewReader(valid))
	if err != nil || !bytes.Equal(got, valid) {
		t.Fatalf("readMessage valid = (%x, %v), want (%x, nil)", got, err, valid)
	}

	if _, err := readMessage(bytes.NewReader([]byte{0x42, 0x00})); err == nil {
		t.Error("readMessage short header = nil, want error")
	}

	tooBig := []byte{0x42, 0x00, 0x7B, typeStructure, 0x01, 0x00, 0x00, 0x00}
	if _, err := readMessage(bytes.NewReader(tooBig)); err == nil {
		t.Error("readMessage oversized length = nil, want error")
	}

	shortBody := []byte{0x42, 0x00, 0x7B, typeStructure, 0x00, 0x00, 0x00, 0x10, 0x00}
	if _, err := readMessage(bytes.NewReader(shortBody)); err == nil {
		t.Error("readMessage short body = nil, want error")
	}

	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return now }
	if !s.clock().Equal(now) {
		t.Errorf("clock = %v, want %v", s.clock(), now)
	}
	if d := s.Descriptor(); d.Name != Name || d.Type != sdk.TypeSource {
		t.Errorf("unexpected descriptor: %+v", d)
	}
	if err := s.Open(context.Background(), sdk.Config{}); err == nil {
		t.Error("Open without endpoint = nil, want error")
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Close = %v, want nil", err)
	}
	// Unopened source Gather is a no-op.
	if err := New().Gather(context.Background(), &errSink{}); err != nil {
		t.Errorf("unopened Gather = %v, want nil", err)
	}

	// Transport error in Locate propagates.
	wantErr := errors.New("transport down")
	s.tr = &stubTransport{fn: func(context.Context, []byte) ([]byte, error) { return nil, wantErr }}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"endpoint": "hsm.local"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Gather(context.Background(), &errSink{}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather transport err = %v, want %v", err, wantErr)
	}

	// Sink emit error propagates after Locate + GetAttributes succeed.
	fs := &fakeServer{t: t, uids: []string{"k1"}}
	s2 := New()
	s2.tr = fs
	_ = s2.Open(context.Background(), sdk.Config{Settings: map[string]string{"endpoint": "hsm.local:5696"}})
	sinkErr := errors.New("emit failed")
	if err := s2.Gather(context.Background(), &errSink{err: sinkErr}); !errors.Is(err, sinkErr) {
		t.Fatalf("Gather sink err = %v, want %v", err, sinkErr)
	}

	// Canceled context stops before GetAttributes.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s2.Gather(ctx, &errSink{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Gather canceled = %v, want context.Canceled", err)
	}
}
