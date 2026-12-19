// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"errors"
	"math/big"
	"slices"
	"testing"
	"time"
)

func mustMarshalASN1(t *testing.T, v any) []byte {
	t.Helper()
	b, err := asn1.Marshal(v)
	if err != nil {
		t.Fatalf("asn1.Marshal(%T): %v", v, err)
	}
	return b
}

func buildQCStatementDER(t *testing.T, oid asn1.ObjectIdentifier, infoDER []byte) []byte {
	t.Helper()
	body := mustMarshalASN1(t, oid)
	if len(infoDER) > 0 {
		body = append(body, infoDER...)
	}
	return mustMarshalASN1(t, asn1.RawValue{
		Class:      asn1.ClassUniversal,
		Tag:        asn1.TagSequence,
		IsCompound: true,
		Bytes:      body,
	})
}

func buildQCStatementsExtDER(t *testing.T, statements ...[]byte) []byte {
	t.Helper()
	var body []byte
	for _, st := range statements {
		body = append(body, st...)
	}
	return mustMarshalASN1(t, asn1.RawValue{
		Class:      asn1.ClassUniversal,
		Tag:        asn1.TagSequence,
		IsCompound: true,
		Bytes:      body,
	})
}

func buildQCTypeInfoDER(t *testing.T, oids ...asn1.ObjectIdentifier) []byte {
	t.Helper()
	return mustMarshalASN1(t, oids)
}

func mustIssueTestCert(t *testing.T, extraExts ...pkix.Extension) *x509.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("ecdsa.GenerateKey: %v", err)
	}
	now := time.Now().UTC().Add(-time.Hour)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject: pkix.Name{
			CommonName: "EU eID Test User",
			Country:    []string{"ES"},
		},
		NotBefore:             now,
		NotAfter:              now.Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		ExtraExtensions:       extraExts,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("x509.CreateCertificate: %v", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("x509.ParseCertificate: %v", err)
	}
	return cert
}

func TestParseQCStatements_ValidQualifiedEUEIDCert(t *testing.T) {
	// Include QcCompliance, QcSSCD, QcType(esign), and an extra ETSI statement
	// (QcRetentionPeriod 0.4.0.1862.1.3 = INTEGER 15) to verify RFC 3739 extensibility.
	retentionOID := asn1.ObjectIdentifier{0, 4, 0, 1862, 1, 3}
	extDER := buildQCStatementsExtDER(t,
		buildQCStatementDER(t, OIDQCCompliance, nil),
		buildQCStatementDER(t, OIDQCSSCD, nil),
		buildQCStatementDER(t, OIDQCType, buildQCTypeInfoDER(t, OIDQCTypeESign)),
		buildQCStatementDER(t, retentionOID, mustMarshalASN1(t, 15)),
	)
	cert := mustIssueTestCert(t, pkix.Extension{
		Id:    OIDExtQCStatements,
		Value: extDER,
	})

	qc, err := ParseQCStatements(cert)
	if err != nil {
		t.Fatalf("ParseQCStatements: unexpected error: %v", err)
	}
	if !qc.Present || !qc.Qualified || !qc.QSCD {
		t.Fatalf("got %+v, want Present=true Qualified=true QSCD=true", qc)
	}
	if !slices.Equal(qc.Types, []string{QCTypeESign}) {
		t.Fatalf("got Types=%v, want [%s]", qc.Types, QCTypeESign)
	}

	if err := ValidateQCPolicy(qc, true, true, []string{QCTypeESign}); err != nil {
		t.Fatalf("ValidateQCPolicy(strict esign): unexpected error: %v", err)
	}
	if err := ValidateQCPolicy(qc, true, true, nil); err != nil {
		t.Fatalf("ValidateQCPolicy(any type): unexpected error: %v", err)
	}
}

func TestParseQCStatements_QCTypesVariantsAndDeduplication(t *testing.T) {
	unknownTypeOID := asn1.ObjectIdentifier{0, 4, 0, 1862, 1, 6, 99}
	extDER := buildQCStatementsExtDER(t,
		buildQCStatementDER(t, OIDQCCompliance, nil),
		buildQCStatementDER(t, OIDQCType, buildQCTypeInfoDER(t,
			OIDQCTypeESeal,
			OIDQCTypeWeb,
			OIDQCTypeESeal, // duplicate should be deduplicated
			unknownTypeOID, // unknown QcType OID should be ignored safely
		)),
	)
	cert := mustIssueTestCert(t, pkix.Extension{
		Id:    OIDExtQCStatements,
		Value: extDER,
	})

	qc, err := ParseQCStatements(cert)
	if err != nil {
		t.Fatalf("ParseQCStatements: unexpected error: %v", err)
	}
	want := []string{QCTypeESeal, QCTypeWeb}
	if !slices.Equal(qc.Types, want) {
		t.Fatalf("got Types=%v, want %v", qc.Types, want)
	}
	if err := ValidateQCPolicy(qc, true, false, []string{QCTypeWeb}); err != nil {
		t.Fatalf("ValidateQCPolicy(web): unexpected error: %v", err)
	}
	if err := ValidateQCPolicy(qc, true, false, []string{QCTypeESign}); !errors.Is(err, ErrQCTypeDisallowed) {
		t.Fatalf("ValidateQCPolicy(esign): got %v, want ErrQCTypeDisallowed", err)
	}
}

func TestParseQCStatements_NonQualifiedCert(t *testing.T) {
	cert := mustIssueTestCert(t)

	qc, err := ParseQCStatements(cert)
	if err != nil {
		t.Fatalf("ParseQCStatements(non-qualified): unexpected error: %v", err)
	}
	if qc.Present || qc.Qualified || qc.QSCD || len(qc.Types) != 0 {
		t.Fatalf("got %+v, want zero QCStatements", qc)
	}

	if err := ValidateQCPolicy(qc, false, false, nil); err != nil {
		t.Fatalf("ValidateQCPolicy(disabled): unexpected error: %v", err)
	}
	if err := ValidateQCPolicy(qc, true, false, nil); !errors.Is(err, ErrQCStatementsMissing) {
		t.Fatalf("ValidateQCPolicy(requireQualified): got %v, want ErrQCStatementsMissing", err)
	}
	if err := ValidateQCPolicy(qc, false, true, nil); !errors.Is(err, ErrQCStatementsMissing) {
		t.Fatalf("ValidateQCPolicy(requireQSCD): got %v, want ErrQCStatementsMissing", err)
	}
	if err := ValidateQCPolicy(qc, false, false, []string{QCTypeESign}); !errors.Is(err, ErrQCStatementsMissing) {
		t.Fatalf("ValidateQCPolicy(allowedTypes): got %v, want ErrQCStatementsMissing", err)
	}
}

func TestParseQCStatements_MissingComplianceOrQSCD(t *testing.T) {
	t.Run("missing QcCompliance", func(t *testing.T) {
		extDER := buildQCStatementsExtDER(t,
			buildQCStatementDER(t, OIDQCSSCD, nil),
			buildQCStatementDER(t, OIDQCType, buildQCTypeInfoDER(t, OIDQCTypeESign)),
		)
		cert := mustIssueTestCert(t, pkix.Extension{Id: OIDExtQCStatements, Value: extDER})

		qc, err := ParseQCStatements(cert)
		if err != nil {
			t.Fatalf("ParseQCStatements: unexpected error: %v", err)
		}
		if !qc.Present || qc.Qualified || !qc.QSCD {
			t.Fatalf("got %+v, want Present=true Qualified=false QSCD=true", qc)
		}
		if err := ValidateQCPolicy(qc, true, false, nil); !errors.Is(err, ErrQCComplianceRequired) {
			t.Fatalf("got %v, want ErrQCComplianceRequired", err)
		}
	})

	t.Run("missing QcSSCD", func(t *testing.T) {
		extDER := buildQCStatementsExtDER(t,
			buildQCStatementDER(t, OIDQCCompliance, nil),
			buildQCStatementDER(t, OIDQCType, buildQCTypeInfoDER(t, OIDQCTypeESign)),
		)
		cert := mustIssueTestCert(t, pkix.Extension{Id: OIDExtQCStatements, Value: extDER})

		qc, err := ParseQCStatements(cert)
		if err != nil {
			t.Fatalf("ParseQCStatements: unexpected error: %v", err)
		}
		if !qc.Present || !qc.Qualified || qc.QSCD {
			t.Fatalf("got %+v, want Present=true Qualified=true QSCD=false", qc)
		}
		if err := ValidateQCPolicy(qc, true, false, []string{QCTypeESign}); err != nil {
			t.Fatalf("ValidateQCPolicy(without QSCD): unexpected error: %v", err)
		}
		if err := ValidateQCPolicy(qc, true, true, []string{QCTypeESign}); !errors.Is(err, ErrQSCDRequired) {
			t.Fatalf("ValidateQCPolicy(requireQSCD): got %v, want ErrQSCDRequired", err)
		}
	})

	t.Run("missing QcType when allowedTypes configured", func(t *testing.T) {
		extDER := buildQCStatementsExtDER(t,
			buildQCStatementDER(t, OIDQCCompliance, nil),
			buildQCStatementDER(t, OIDQCSSCD, nil),
		)
		cert := mustIssueTestCert(t, pkix.Extension{Id: OIDExtQCStatements, Value: extDER})

		qc, err := ParseQCStatements(cert)
		if err != nil {
			t.Fatalf("ParseQCStatements: unexpected error: %v", err)
		}
		if err := ValidateQCPolicy(qc, true, true, []string{QCTypeESign}); !errors.Is(err, ErrQCTypeDisallowed) {
			t.Fatalf("got %v, want ErrQCTypeDisallowed", err)
		}
	})
}

func TestParseQCStatements_MalformedAndTrailingDER(t *testing.T) {
	validCompliance := buildQCStatementDER(t, OIDQCCompliance, nil)
	validExt := buildQCStatementsExtDER(t, validCompliance)

	// Build a statement with 3 elements (OID + info + trailing element).
	threeElemBody := append(mustMarshalASN1(t, asn1.ObjectIdentifier{0, 4, 0, 1862, 1, 3}), mustMarshalASN1(t, 1)...)
	threeElemBody = append(threeElemBody, mustMarshalASN1(t, 2)...)
	threeElemStmt := mustMarshalASN1(t, asn1.RawValue{
		Class:      asn1.ClassUniversal,
		Tag:        asn1.TagSequence,
		IsCompound: true,
		Bytes:      threeElemBody,
	})

	// Build > maxQCStatementsCount statements.
	tooManyStmts := make([][]byte, maxQCStatementsCount+1)
	for i := range tooManyStmts {
		tooManyStmts[i] = validCompliance
	}

	// Build > maxQCTypesCount QcType OIDs.
	tooManyTypes := make([]asn1.ObjectIdentifier, maxQCTypesCount+1)
	for i := range tooManyTypes {
		tooManyTypes[i] = OIDQCTypeESign
	}

	// Build QcType with a non-OID element inside SEQUENCE.
	qcTypeNonOID := mustMarshalASN1(t, asn1.RawValue{
		Class:      asn1.ClassUniversal,
		Tag:        asn1.TagSequence,
		IsCompound: true,
		Bytes:      mustMarshalASN1(t, 42),
	})

	cases := []struct {
		name string
		der  []byte
	}{
		{
			name: "empty extension bytes",
			der:  []byte{},
		},
		{
			name: "truncated outer sequence",
			der:  []byte{0x30, 0x10, 0x30, 0x05},
		},
		{
			name: "non-sequence outer tag",
			der:  mustMarshalASN1(t, []byte{0x01, 0x02}),
		},
		{
			name: "non-sequence statement element",
			der:  buildQCStatementsExtDER(t, mustMarshalASN1(t, 123)),
		},
		{
			name: "empty statement sequence",
			der: buildQCStatementsExtDER(t, mustMarshalASN1(t, asn1.RawValue{
				Class:      asn1.ClassUniversal,
				Tag:        asn1.TagSequence,
				IsCompound: true,
			})),
		},
		{
			name: "non-oid statementId",
			der: buildQCStatementsExtDER(t, mustMarshalASN1(t, asn1.RawValue{
				Class:      asn1.ClassUniversal,
				Tag:        asn1.TagSequence,
				IsCompound: true,
				Bytes:      mustMarshalASN1(t, 7),
			})),
		},
		{
			name: "trailing zero byte after outer sequence",
			der:  append(slices.Clone(validExt), 0x00),
		},
		{
			name: "trailing ASN.1 NULL after outer sequence",
			der:  append(slices.Clone(validExt), 0x05, 0x00),
		},
		{
			name: "trailing element inside QCStatement",
			der:  buildQCStatementsExtDER(t, threeElemStmt),
		},
		{
			name: "unexpected statementInfo on QcCompliance",
			der:  buildQCStatementsExtDER(t, buildQCStatementDER(t, OIDQCCompliance, mustMarshalASN1(t, 1))),
		},
		{
			name: "unexpected statementInfo on QcSSCD",
			der:  buildQCStatementsExtDER(t, buildQCStatementDER(t, OIDQCSSCD, mustMarshalASN1(t, true))),
		},
		{
			name: "QcType missing statementInfo",
			der:  buildQCStatementsExtDER(t, buildQCStatementDER(t, OIDQCType, nil)),
		},
		{
			name: "QcType with bare OID instead of SEQUENCE OF OID",
			der:  buildQCStatementsExtDER(t, buildQCStatementDER(t, OIDQCType, mustMarshalASN1(t, OIDQCTypeESign))),
		},
		{
			name: "QcType with empty SEQUENCE",
			der:  buildQCStatementsExtDER(t, buildQCStatementDER(t, OIDQCType, buildQCTypeInfoDER(t))),
		},
		{
			name: "QcType with non-OID element",
			der:  buildQCStatementsExtDER(t, buildQCStatementDER(t, OIDQCType, qcTypeNonOID)),
		},
		{
			name: "too many statements",
			der:  buildQCStatementsExtDER(t, tooManyStmts...),
		},
		{
			name: "too many QcType entries",
			der:  buildQCStatementsExtDER(t, buildQCStatementDER(t, OIDQCType, buildQCTypeInfoDER(t, tooManyTypes...))),
		},
		{
			name: "oversized extension payload",
			der:  make([]byte, maxQCStatementsExtensionBytes+1),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Verify ParseQCStatementsDER directly.
			qc, err := ParseQCStatementsDER(tc.der)
			if !errors.Is(err, ErrMalformedQCStatements) {
				t.Fatalf("ParseQCStatementsDER: got err=%v, want ErrMalformedQCStatements", err)
			}
			if qc.Present || qc.Qualified || qc.QSCD || len(qc.Types) != 0 {
				t.Fatalf("ParseQCStatementsDER returned non-zero QCStatements on error: %+v", qc)
			}

			// Also verify through a real DER-encoded X.509 certificate for reasonably sized extensions.
			if len(tc.der) <= maxQCStatementsExtensionBytes {
				cert := mustIssueTestCert(t, pkix.Extension{
					Id:    OIDExtQCStatements,
					Value: tc.der,
				})
				qcCert, err := ParseQCStatements(cert)
				if !errors.Is(err, ErrMalformedQCStatements) {
					t.Fatalf("ParseQCStatements(cert): got err=%v, want ErrMalformedQCStatements", err)
				}
				if qcCert.Present || qcCert.Qualified || qcCert.QSCD || len(qcCert.Types) != 0 {
					t.Fatalf("ParseQCStatements(cert) returned non-zero QCStatements on error: %+v", qcCert)
				}
			}
		})
	}
}

func TestParseQCStatements_NilCertAndDuplicateExtension(t *testing.T) {
	if _, err := ParseQCStatements(nil); !errors.Is(err, ErrMalformedQCStatements) {
		t.Fatalf("ParseQCStatements(nil): got %v, want ErrMalformedQCStatements", err)
	}

	validExt := pkix.Extension{
		Id:    OIDExtQCStatements,
		Value: buildQCStatementsExtDER(t, buildQCStatementDER(t, OIDQCCompliance, nil)),
	}
	dupCert := &x509.Certificate{
		Extensions: []pkix.Extension{validExt, validExt},
	}
	if _, err := ParseQCStatements(dupCert); !errors.Is(err, ErrMalformedQCStatements) {
		t.Fatalf("ParseQCStatements(duplicate ext): got %v, want ErrMalformedQCStatements", err)
	}
}

func TestPIVRevocationConfigAndModes(t *testing.T) {
	for _, valid := range []string{"", PIVRevocationModeOCSPThenCRL, PIVRevocationModeOCSPOnly, PIVRevocationModeCRLOnly} {
		if !ValidPIVRevocationMode(valid) {
			t.Fatalf("ValidPIVRevocationMode(%q) = false, want true", valid)
		}
		got, err := NormalizedPIVRevocationMode(valid)
		if err != nil {
			t.Fatalf("NormalizedPIVRevocationMode(%q): unexpected error: %v", valid, err)
		}
		want := valid
		if want == "" {
			want = PIVRevocationModeOCSPThenCRL
		}
		if got != want {
			t.Fatalf("NormalizedPIVRevocationMode(%q) = %q, want %q", valid, got, want)
		}
	}

	for _, invalid := range []string{"none", "disabled", "OCSP_ONLY", "crl"} {
		if ValidPIVRevocationMode(invalid) {
			t.Fatalf("ValidPIVRevocationMode(%q) = true, want false", invalid)
		}
		if _, err := NormalizedPIVRevocationMode(invalid); err == nil {
			t.Fatalf("NormalizedPIVRevocationMode(%q) = nil error, want error", invalid)
		}
	}

	var nilCfg *PIVConfig
	if got := nilCfg.RevocationConfig(); got.Mode != PIVRevocationModeOCSPThenCRL || got.AllowPrivateEndpoints || got.AllowUnknown {
		t.Fatalf("nil PIVConfig.RevocationConfig() = %+v, want safe defaults", got)
	}

	cfg := &PIVConfig{
		RevocationMode:                  PIVRevocationModeCRLOnly,
		AllowPrivateRevocationEndpoints: true,
		AllowOCSPUnknown:                true,
		StaticCRLs:                      []*x509.RevocationList{{}},
	}
	rc := cfg.RevocationConfig()
	if rc.Mode != PIVRevocationModeCRLOnly || !rc.AllowPrivateEndpoints || !rc.AllowUnknown || len(rc.StaticCRLs) != 1 {
		t.Fatalf("PIVConfig.RevocationConfig() = %+v", rc)
	}

	for _, valid := range []string{QCTypeESign, QCTypeESeal, QCTypeWeb} {
		if !ValidQCType(valid) {
			t.Fatalf("ValidQCType(%q) = false, want true", valid)
		}
	}
	for _, invalid := range []string{"", "ESIGN", "qct-esign", "other"} {
		if ValidQCType(invalid) {
			t.Fatalf("ValidQCType(%q) = true, want false", invalid)
		}
	}
}
