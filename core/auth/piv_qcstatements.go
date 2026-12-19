// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"crypto/x509"
	"encoding/asn1"
	"errors"
	"slices"
)

// RFC 3739 and ETSI EN 319 412-5 object identifiers for qualified X.509
// certificate statements (id-pe-qcStatements).
var (
	// OIDExtQCStatements is RFC 3739 id-pe-qcStatements (1.3.6.1.5.5.7.1.3).
	OIDExtQCStatements = asn1.ObjectIdentifier{1, 3, 6, 1, 5, 5, 7, 1, 3}
	// OIDQCCompliance is ETSI EN 319 412-5 esi4-qcStatement-1 / id-etsi-qcs-QcCompliance (0.4.0.1862.1.1).
	OIDQCCompliance = asn1.ObjectIdentifier{0, 4, 0, 1862, 1, 1}
	// OIDQCSSCD is ETSI EN 319 412-5 esi4-qcStatement-4 / id-etsi-qcs-QcSSCD (0.4.0.1862.1.4).
	OIDQCSSCD = asn1.ObjectIdentifier{0, 4, 0, 1862, 1, 4}
	// OIDQCType is ETSI EN 319 412-5 esi4-qcStatement-6 / id-etsi-qcs-QcType (0.4.0.1862.1.6).
	OIDQCType = asn1.ObjectIdentifier{0, 4, 0, 1862, 1, 6}
	// OIDQCTypeESign is ETSI EN 319 412-5 id-etsi-qct-esign (0.4.0.1862.1.6.1).
	OIDQCTypeESign = asn1.ObjectIdentifier{0, 4, 0, 1862, 1, 6, 1}
	// OIDQCTypeESeal is ETSI EN 319 412-5 id-etsi-qct-eseal (0.4.0.1862.1.6.2).
	OIDQCTypeESeal = asn1.ObjectIdentifier{0, 4, 0, 1862, 1, 6, 2}
	// OIDQCTypeWeb is ETSI EN 319 412-5 id-etsi-qct-web (0.4.0.1862.1.6.3).
	OIDQCTypeWeb = asn1.ObjectIdentifier{0, 4, 0, 1862, 1, 6, 3}
)

// Canonical ETSI EN 319 412-5 QcType labels.
const (
	QCTypeESign = "esign"
	QCTypeESeal = "eseal"
	QCTypeWeb   = "web"
)

// Bounds guarding ASN.1 parsing against oversized or pathological extensions.
const (
	maxQCStatementsExtensionBytes = 64 << 10 // 64 KiB
	maxQCStatementsCount          = 64
	maxQCTypesCount               = 16
)

// QCStatements parsing and policy errors.
var (
	// ErrMalformedQCStatements means the certificate's id-pe-qcStatements
	// extension failed strict DER validation (invalid tags, truncated/trailing
	// bytes, unexpected statementInfo, duplicate extensions, or exceeded bounds).
	ErrMalformedQCStatements = errors.New("auth: malformed qcStatements extension")
	// ErrQCStatementsMissing means the certificate lacks an id-pe-qcStatements
	// extension while a qualified certificate policy is active.
	ErrQCStatementsMissing = errors.New("auth: qcStatements extension missing")
	// ErrQCComplianceRequired means id-etsi-qcs-QcCompliance (0.4.0.1862.1.1)
	// was not present in the certificate's qcStatements extension.
	ErrQCComplianceRequired = errors.New("auth: qualified certificate compliance statement required")
	// ErrQSCDRequired means id-etsi-qcs-QcSSCD (0.4.0.1862.1.4) was not present
	// in the certificate's qcStatements extension.
	ErrQSCDRequired = errors.New("auth: qualified signature creation device statement required")
	// ErrQCTypeDisallowed means none of the certificate's QcType OIDs matched
	// the configured AllowedQCTypes policy.
	ErrQCTypeDisallowed = errors.New("auth: certificate qcType not permitted by policy")
)

// QCStatements holds the parsed ETSI EN 319 412-5 attributes from an X.509
// certificate's id-pe-qcStatements (1.3.6.1.5.5.7.1.3) extension.
type QCStatements struct {
	// Present is true when the certificate carries an id-pe-qcStatements extension.
	Present bool
	// Qualified is true when id-etsi-qcs-QcCompliance (0.4.0.1862.1.1) is present.
	Qualified bool
	// QSCD is true when id-etsi-qcs-QcSSCD (0.4.0.1862.1.4) is present.
	QSCD bool
	// Types lists recognized ETSI QcType labels ("esign", "eseal", "web")
	// declared in id-etsi-qcs-QcType (0.4.0.1862.1.6), deduplicated in order.
	Types []string
}

// ValidQCType reports whether label is a canonical ETSI QcType label.
func ValidQCType(label string) bool {
	switch label {
	case QCTypeESign, QCTypeESeal, QCTypeWeb:
		return true
	default:
		return false
	}
}

// ParseQCStatements extracts and strictly parses the RFC 3739 / ETSI EN 319 412-5
// id-pe-qcStatements extension from cert.
//
// If cert does not carry the extension, ParseQCStatements returns a zero
// QCStatements (Present: false) and a nil error. A nil certificate, duplicate
// id-pe-qcStatements extensions, or any malformed DER fails closed with
// ErrMalformedQCStatements.
func ParseQCStatements(cert *x509.Certificate) (QCStatements, error) {
	if cert == nil {
		return QCStatements{}, ErrMalformedQCStatements
	}
	var found bool
	var raw []byte
	for _, ext := range cert.Extensions {
		if ext.Id.Equal(OIDExtQCStatements) {
			if found {
				// RFC 5280 §4.2 forbids duplicate extensions of the same OID.
				return QCStatements{}, ErrMalformedQCStatements
			}
			found = true
			raw = ext.Value
		}
	}
	if !found {
		return QCStatements{}, nil
	}
	return ParseQCStatementsDER(raw)
}

// ParseQCStatementsDER strictly parses raw DER bytes of an id-pe-qcStatements
// extension value:
//
//	QCStatements ::= SEQUENCE OF QCStatement
//	QCStatement  ::= SEQUENCE {
//	    statementId   OBJECT IDENTIFIER,
//	    statementInfo ANY DEFINED BY statementId OPTIONAL
//	}
//
// Trailing bytes at any nesting level, non-SEQUENCE containers, unexpected
// statementInfo on QcCompliance or QcSSCD, missing or malformed QcType info,
// and bounds violations fail closed with ErrMalformedQCStatements.
// Unknown statementId OIDs with syntactically valid DER are skipped per
// RFC 3739 extensibility.
func ParseQCStatementsDER(der []byte) (QCStatements, error) {
	if len(der) == 0 || len(der) > maxQCStatementsExtensionBytes {
		return QCStatements{}, ErrMalformedQCStatements
	}

	var outer asn1.RawValue
	rest, err := asn1.Unmarshal(der, &outer)
	if err != nil || len(rest) != 0 {
		return QCStatements{}, ErrMalformedQCStatements
	}
	if outer.Class != asn1.ClassUniversal || outer.Tag != asn1.TagSequence || !outer.IsCompound {
		return QCStatements{}, ErrMalformedQCStatements
	}

	out := QCStatements{Present: true}
	remaining := outer.Bytes
	count := 0
	for len(remaining) > 0 {
		count++
		if count > maxQCStatementsCount {
			return QCStatements{}, ErrMalformedQCStatements
		}

		var elem asn1.RawValue
		remaining, err = asn1.Unmarshal(remaining, &elem)
		if err != nil {
			return QCStatements{}, ErrMalformedQCStatements
		}
		if elem.Class != asn1.ClassUniversal || elem.Tag != asn1.TagSequence || !elem.IsCompound {
			return QCStatements{}, ErrMalformedQCStatements
		}

		var stmtID asn1.ObjectIdentifier
		infoRest, err := asn1.Unmarshal(elem.Bytes, &stmtID)
		if err != nil || len(stmtID) == 0 {
			return QCStatements{}, ErrMalformedQCStatements
		}

		var hasInfo bool
		var infoVal asn1.RawValue
		if len(infoRest) > 0 {
			trailing, err := asn1.Unmarshal(infoRest, &infoVal)
			if err != nil || len(trailing) != 0 {
				return QCStatements{}, ErrMalformedQCStatements
			}
			hasInfo = true
		}

		switch {
		case stmtID.Equal(OIDQCCompliance):
			// ETSI EN 319 412-5 §4.2.1: esi4-qcStatement-1 carries no statementInfo.
			if hasInfo {
				return QCStatements{}, ErrMalformedQCStatements
			}
			out.Qualified = true

		case stmtID.Equal(OIDQCSSCD):
			// ETSI EN 319 412-5 §4.2.3: esi4-qcStatement-4 carries no statementInfo.
			if hasInfo {
				return QCStatements{}, ErrMalformedQCStatements
			}
			out.QSCD = true

		case stmtID.Equal(OIDQCType):
			// ETSI EN 319 412-5 §4.2.3: esi4-qcStatement-6 requires QcType ::= SEQUENCE OF OBJECT IDENTIFIER.
			if !hasInfo {
				return QCStatements{}, ErrMalformedQCStatements
			}
			parsedTypes, err := parseQCTypes(infoVal)
			if err != nil {
				return QCStatements{}, err
			}
			for _, t := range parsedTypes {
				if !slices.Contains(out.Types, t) {
					out.Types = append(out.Types, t)
				}
			}
		}
	}

	return out, nil
}

// ValidateQCPolicy evaluates parsed QCStatements against the configured EU
// qualified certificate policy, failing closed on any missing or disallowed
// requirement.
func ValidateQCPolicy(qc QCStatements, requireQualified, requireQSCD bool, allowedTypes []string) error {
	if !requireQualified && !requireQSCD && len(allowedTypes) == 0 {
		return nil
	}
	if !qc.Present {
		return ErrQCStatementsMissing
	}
	if requireQualified && !qc.Qualified {
		return ErrQCComplianceRequired
	}
	if requireQSCD && !qc.QSCD {
		return ErrQSCDRequired
	}
	if len(allowedTypes) > 0 {
		matched := false
		for _, t := range qc.Types {
			if ValidQCType(t) && slices.Contains(allowedTypes, t) {
				matched = true
				break
			}
		}
		if !matched {
			return ErrQCTypeDisallowed
		}
	}
	return nil
}

func parseQCTypes(info asn1.RawValue) ([]string, error) {
	if info.Class != asn1.ClassUniversal || info.Tag != asn1.TagSequence || !info.IsCompound {
		return nil, ErrMalformedQCStatements
	}
	rem := info.Bytes
	if len(rem) == 0 {
		return nil, ErrMalformedQCStatements
	}
	var types []string
	count := 0
	for len(rem) > 0 {
		count++
		if count > maxQCTypesCount {
			return nil, ErrMalformedQCStatements
		}
		var oid asn1.ObjectIdentifier
		var err error
		rem, err = asn1.Unmarshal(rem, &oid)
		if err != nil || len(oid) == 0 {
			return nil, ErrMalformedQCStatements
		}
		if label, ok := qcTypeLabel(oid); ok {
			if !slices.Contains(types, label) {
				types = append(types, label)
			}
		}
	}
	return types, nil
}

func qcTypeLabel(oid asn1.ObjectIdentifier) (string, bool) {
	switch {
	case oid.Equal(OIDQCTypeESign):
		return QCTypeESign, true
	case oid.Equal(OIDQCTypeESeal):
		return QCTypeESeal, true
	case oid.Equal(OIDQCTypeWeb):
		return QCTypeWeb, true
	default:
		return "", false
	}
}
