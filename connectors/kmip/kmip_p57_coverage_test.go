// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package kmip

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type transportP57 struct {
	fn func(ctx context.Context, req []byte) ([]byte, error)
}

func (t transportP57) roundTrip(ctx context.Context, req []byte) ([]byte, error) {
	return t.fn(ctx, req)
}

type sinkP57 struct {
	obs []model.Observation
	err error
}

func (s *sinkP57) Emit(_ context.Context, o model.Observation) error {
	if s.err != nil {
		return s.err
	}
	s.obs = append(s.obs, o)
	return nil
}

func TestTTLVDecodeAllTypesAndErrorsP57(t *testing.T) {
	var longBuf [8]byte
	binary.BigEndian.PutUint64(longBuf[:], 1780000000)

	var boolTrue [8]byte
	boolTrue[7] = 1
	var boolFalse [8]byte

	var body []byte
	body = encode(body, 0x420001, typeLongInteger, longBuf[:])
	body = encode(body, 0x420002, typeDateTime, longBuf[:])
	body = encode(body, 0x420003, typeInterval, longBuf[:])
	body = encode(body, 0x420004, typeBoolean, boolTrue[:])
	body = encode(body, 0x420005, typeBoolean, boolFalse[:])
	body = encode(body, 0x420006, typeByteString, []byte{0xDE, 0xAD, 0xBE})
	body = encode(body, 0x420007, typeBigInteger, []byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08})
	body = encode(body, 0x420008, 0x7F, []byte{0xAA, 0xBB})
	body = encInteger(body, 0x420009, -42)
	raw := encStructure(nil, tagAttributes, body)

	root, n, err := decode(raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if n != len(raw) || len(root.children) != 9 {
		t.Fatalf("decoded len=%d children=%d", n, len(root.children))
	}
	if root.children[0].i != 1780000000 || root.children[1].i != 1780000000 || root.children[2].i != 1780000000 {
		t.Fatalf("long/datetime/interval mismatch: %+v", root.children[:3])
	}
	if !root.children[3].b || root.children[4].b {
		t.Fatalf("boolean mismatch: true=%v false=%v", root.children[3].b, root.children[4].b)
	}
	if !bytes.Equal(root.children[5].raw, []byte{0xDE, 0xAD, 0xBE}) {
		t.Fatalf("bytestring = %x", root.children[5].raw)
	}
	if !bytes.Equal(root.children[7].raw, []byte{0xAA, 0xBB}) {
		t.Fatalf("unknown forward-compat type = %x", root.children[7].raw)
	}
	if root.children[8].i != -42 {
		t.Fatalf("negative integer = %d, want -42", root.children[8].i)
	}
	if _, ok := root.firstText(); ok {
		t.Fatal("firstText should return false when no TextString child exists")
	}

	// Truncation error paths.
	shortCases := [][]byte{
		{0x42, 0x00, 0x01}, // < 8 bytes header
		{0x42, 0x00, 0x01, typeTextString, 0, 0, 0, 16, 0, 0}, // length > buffer
		{0x42, 0x00, 0x01, typeInteger, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0, 0, 0},
		{0x42, 0x00, 0x01, typeLongInteger, 0, 0, 0, 4, 0, 0, 0, 0, 0, 0, 0, 0},
		{0x42, 0x00, 0x01, typeBoolean, 0, 0, 0, 4, 0, 0, 0, 0, 0, 0, 0, 0},
		encStructure(nil, tagAttributes, []byte{0x42, 0x00}), // truncated child
	}
	for i, tc := range shortCases {
		if _, _, err := decode(tc); !errors.Is(err, errTruncated) {
			t.Errorf("shortCase[%d] err = %v, want errTruncated", i, err)
		}
	}
}

func TestReadMessageFramingAndBoundsP57(t *testing.T) {
	msg := encTextString(nil, tagUniqueIdentifier, "key-1") // 5 bytes -> padded to 8
	got, err := readMessage(bytes.NewReader(msg))
	if err != nil || !bytes.Equal(got, msg) {
		t.Fatalf("readMessage valid = (%x, %v)", got, err)
	}

	if _, err := readMessage(bytes.NewReader([]byte{0x42, 0x00})); err == nil {
		t.Fatal("short header should fail")
	}
	if _, err := readMessage(bytes.NewReader(msg[:len(msg)-2])); err == nil {
		t.Fatal("truncated body should fail")
	}

	var oversized [8]byte
	oversized[0] = 0x42
	oversized[3] = typeStructure
	binary.BigEndian.PutUint32(oversized[4:], (8<<20)+16)
	if _, err := readMessage(bytes.NewReader(oversized[:])); err == nil || !strings.Contains(err.Error(), "out of range") {
		t.Fatalf("oversized err = %v, want out of range", err)
	}
}

func TestResponseBatchItemAndParsersP57(t *testing.T) {
	// Wrong root tag.
	wrongRoot := encStructure(nil, tagRequestMessage, nil)
	if _, err := responseBatchItem(wrongRoot); err == nil || !strings.Contains(err.Error(), "want ResponseMessage") {
		t.Fatalf("wrong root err = %v", err)
	}

	// Missing batch item.
	noBatch := encStructure(nil, tagResponseMessage, nil)
	if _, err := responseBatchItem(noBatch); err == nil || !strings.Contains(err.Error(), "no batch item") {
		t.Fatalf("no batch err = %v", err)
	}

	// Operation failed with reason and message.
	var failBatch []byte
	failBatch = encEnumeration(failBatch, tagResultStatus, resultOperationFailed)
	failBatch = encEnumeration(failBatch, tagResultReason, 0x00000001)
	failBatch = encTextString(failBatch, tagResultMessage, "permission denied")
	failResp := encStructure(nil, tagResponseMessage, encStructure(nil, tagBatchItem, failBatch))
	if _, err := responseBatchItem(failResp); err == nil || !strings.Contains(err.Error(), "permission denied") || !strings.Contains(err.Error(), "reason=0x000001") {
		t.Fatalf("failed batch err = %v", err)
	}

	// Missing payload.
	var noPayloadBatch []byte
	noPayloadBatch = encEnumeration(noPayloadBatch, tagResultStatus, resultSuccess)
	noPayloadResp := encStructure(nil, tagResponseMessage, encStructure(nil, tagBatchItem, noPayloadBatch))
	if _, err := responseBatchItem(noPayloadResp); err == nil || !strings.Contains(err.Error(), "no payload") {
		t.Fatalf("no payload err = %v", err)
	}

	// Locate response sorts UIDs and skips empty ones.
	var locPayload []byte
	locPayload = encTextString(locPayload, tagUniqueIdentifier, "uid-b")
	locPayload = encTextString(locPayload, tagUniqueIdentifier, "")
	locPayload = encTextString(locPayload, tagUniqueIdentifier, "uid-a")
	locBatch := encEnumeration(nil, tagResultStatus, resultSuccess)
	locBatch = encStructure(locBatch, tagResponsePayload, locPayload)
	locResp := encStructure(nil, tagResponseMessage, encStructure(nil, tagBatchItem, locBatch))
	uids, err := parseLocateResponse(locResp)
	if err != nil || len(uids) != 2 || uids[0] != "uid-a" || uids[1] != "uid-b" {
		t.Fatalf("parseLocateResponse = (%v, %v)", uids, err)
	}

	// Inline attributes (without tagAttributes wrapper) + empty descriptor fallback.
	var inlinePayload []byte
	inlinePayload = encEnumeration(inlinePayload, tagObjectType, 0x02)
	inlinePayload = encEnumeration(inlinePayload, tagCryptographicAlg, 0x37)
	inlinePayload = encInteger(inlinePayload, tagCryptographicLength, 256)
	inlinePayload = encEnumeration(inlinePayload, tagState, 0x02)
	inlinePayload = encStructure(inlinePayload, tagName, encTextString(nil, 0x420055, "signing-key"))
	attrBatch := encEnumeration(nil, tagResultStatus, resultSuccess)
	attrBatch = encStructure(attrBatch, tagResponsePayload, inlinePayload)
	attrResp := encStructure(nil, tagResponseMessage, encStructure(nil, tagBatchItem, attrBatch))
	ka, err := parseGetAttributesResponse(attrResp)
	if err != nil {
		t.Fatalf("parseGetAttributesResponse: %v", err)
	}
	wantDesc := "type=SymmetricKey;alg=Ed25519;bits=256;state=Active;name=signing-key"
	if ka.descriptor() != wantDesc {
		t.Fatalf("descriptor = %q, want %q", ka.descriptor(), wantDesc)
	}
	if (keyAttrs{}).descriptor() != "kmip.object" {
		t.Fatalf("empty descriptor = %q, want kmip.object", (keyAttrs{}).descriptor())
	}
}

func TestEnumTablesCompleteP57(t *testing.T) {
	objExpect := map[uint32]string{
		0x01: "Certificate", 0x02: "SymmetricKey", 0x03: "PublicKey", 0x04: "PrivateKey",
		0x05: "SplitKey", 0x07: "SecretData", 0x08: "OpaqueObject", 0x09: "PGPKey",
		0x0A: "CertificateRequest", 0xFF: "0x0000FF",
	}
	for k, want := range objExpect {
		if got := objectTypeName(k); got != want {
			t.Errorf("objectTypeName(0x%X) = %q, want %q", k, got, want)
		}
	}

	algExpect := map[uint32]string{
		0x01: "DES", 0x02: "3DES", 0x03: "AES", 0x04: "RSA", 0x05: "DSA", 0x06: "ECDSA",
		0x09: "HMAC-SHA256", 0x0D: "DH", 0x0E: "ECDH", 0x1A: "EC", 0x37: "Ed25519",
		0x38: "Ed448", 0x99: "0x000099",
	}
	for k, want := range algExpect {
		if got := cryptoAlgName(k); got != want {
			t.Errorf("cryptoAlgName(0x%X) = %q, want %q", k, got, want)
		}
	}

	stateExpect := map[uint32]string{
		0x01: "PreActive", 0x02: "Active", 0x03: "Deactivated", 0x04: "Compromised",
		0x05: "Destroyed", 0x06: "DestroyedCompromised", 0x77: "0x000077",
	}
	for k, want := range stateExpect {
		if got := stateName(k); got != want {
			t.Errorf("stateName(0x%X) = %q, want %q", k, got, want)
		}
	}
}

func TestSourceOpenGatherAndContextCancelP57(t *testing.T) {
	s := New()
	if desc := s.Descriptor(); desc.Name != Name || desc.Type != sdk.TypeSource {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err == nil {
		t.Fatal("Open without endpoint must fail")
	}
	// Unconfigured Gather is a no-op.
	if err := s.Gather(context.Background(), &sinkP57{}); err != nil {
		t.Fatalf("unconfigured Gather: %v", err)
	}

	// Bare host gets default port 5696.
	calls := 0
	s.tr = transportP57{fn: func(_ context.Context, _ []byte) ([]byte, error) {
		calls++
		if calls == 1 {
			pl := encTextString(nil, tagUniqueIdentifier, "k-1")
			pl = encTextString(pl, tagUniqueIdentifier, "k-2")
			bi := encEnumeration(nil, tagResultStatus, resultSuccess)
			bi = encStructure(bi, tagResponsePayload, pl)
			return encStructure(nil, tagResponseMessage, encStructure(nil, tagBatchItem, bi)), nil
		}
		bi := encEnumeration(nil, tagResultStatus, resultSuccess)
		bi = encStructure(bi, tagResponsePayload, encStructure(nil, tagAttributes, encEnumeration(nil, tagObjectType, 0x02)))
		return encStructure(nil, tagResponseMessage, encStructure(nil, tagBatchItem, bi)), nil
	}}
	s.now = func() time.Time { return time.Date(2026, 12, 15, 1, 2, 3, 0, time.UTC) }

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"endpoint": "hsm.local"}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.endpoint != "hsm.local:5696" {
		t.Fatalf("endpoint = %q, want hsm.local:5696", s.endpoint)
	}

	sink := &sinkP57{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.obs) != 2 {
		t.Fatalf("emitted %d observations, want 2", len(sink.obs))
	}
	edge, ok := sink.obs[0].(model.EdgeObservation)
	if !ok || edge.ResourceRef != "kmip:hsm.local:5696/k-1" || edge.ToolRef != "type=SymmetricKey" {
		t.Fatalf("unexpected edge: %+v", sink.obs[0])
	}

	// Sink error is propagated.
	calls = 0
	wantErr := errors.New("sink-err")
	if err := s.Gather(context.Background(), &sinkP57{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather sink error = %v, want %v", err, wantErr)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
