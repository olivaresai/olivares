// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/olivaresai/olivares/connectors/redact"
	"github.com/olivaresai/olivares/core/model"
)

const (
	// ActionSessionRequestSecret is the approval action opened by the session MCP
	// olivares_request_secret tool so a person can supply one masked secret inline.
	ActionSessionRequestSecret = "session.request_secret"
	// SubjectKindSessionSecretRequest is the subject kind paired with ActionSessionRequestSecret.
	SubjectKindSessionSecretRequest = "session.secret_request"
	// ActionSessionStartElsewhere is the approval action of a session another session starts
	// in a folder that is not its own.
	ActionSessionStartElsewhere = "session.start_elsewhere"
	// SubjectKindSessionStart is the subject kind paired with ActionSessionStartElsewhere.
	SubjectKindSessionStart = "session.start"
	// SecretDeliveryRef delivers a sealed one-use secret reference to the session.
	SecretDeliveryRef = "secret_ref"
	// SecretDeliveryFile delivers a read-only 0400 ephemeral file path (plus secret_ref).
	SecretDeliveryFile = "file"
)

// ApprovalSecretPrompt carries the non-secret prompt metadata for an interactive
// olivares_request_secret card rendered inline in the session. It never holds a secret value.
type ApprovalSecretPrompt struct {
	Label       string `json:"label"`
	Placeholder string `json:"placeholder,omitempty"`
	URL         string `json:"url,omitempty"`
	Delivery    string `json:"delivery"`
}

// ApprovalReviewOption is one selectable choice of a multi-choice provider prompt.
type ApprovalReviewOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// ApprovalReview is display-only: the reviewed tool and its proven masked facts.
// It is never decoded into execution input or authority. Old requests omit it.
type ApprovalReview struct {
	Tool            string                 `json:"tool"`
	Text            string                 `json:"text"`
	SecurityWarning string                 `json:"security_warning,omitempty"`
	Options         []ApprovalReviewOption `json:"options,omitempty"`
	SelectedOption  string                 `json:"selected_option,omitempty"`
	SecretPrompt    *ApprovalSecretPrompt  `json:"secret_prompt,omitempty"`
}

// approvalReviewRecord retains the display and an engine-only allowance digest.
// The digest is omitted from ApprovalReview and therefore from every public DTO.
type approvalReviewRecord struct {
	ApprovalReview
	SessionAllowanceKey string `json:"session_allowance_key,omitempty"`
}

type approvalReviewContextKey struct{}

// WithApprovalReview attaches to ctx what a person reads of the approval opened under it, for a
// bridge between them that carries no review. A nil review attaches nothing.
func WithApprovalReview(ctx context.Context, review *ApprovalReview) context.Context {
	if review == nil {
		return ctx
	}
	return context.WithValue(ctx, approvalReviewContextKey{}, review)
}

// ApprovalReviewFrom is the review attached to ctx, nil when there is none.
func ApprovalReviewFrom(ctx context.Context) *ApprovalReview {
	review, _ := ctx.Value(approvalReviewContextKey{}).(*ApprovalReview)
	return review
}

func normalizeApprovalReview(review *ApprovalReview, masks []redact.GeneratedMaskSpan) (*ApprovalReview, error) {
	if review == nil {
		if len(masks) != 0 {
			return nil, errors.New("review mask provenance requires a review")
		}
		return nil, nil
	}
	if review.SelectedOption != "" {
		return nil, errors.New("selected_option cannot be set when opening a review")
	}
	if strings.TrimSpace(review.Tool) == "" || len(review.Tool) > maxMatchLen || !utf8.ValidString(review.Tool) || redact.Clean(review.Tool) != review.Tool {
		return nil, errors.New("invalid review tool")
	}
	if strings.TrimSpace(review.Text) == "" || len(review.Text) > maxApprovalReasonLen || !utf8.ValidString(review.Text) {
		return nil, errors.New("invalid or oversized review text")
	}
	text, err := redact.CleanMasked(review.Text, masks)
	if err != nil {
		return nil, err
	}
	if len(text) > maxApprovalReasonLen {
		return nil, errors.New("review text too long")
	}
	warning := strings.TrimSpace(review.SecurityWarning)
	if warning != "" {
		if len(warning) > maxNoteLen || !utf8.ValidString(warning) || redact.Clean(warning) != warning {
			return nil, errors.New("invalid review security warning")
		}
	}
	var options []ApprovalReviewOption
	if len(review.Options) > 0 {
		if len(review.Options) > 32 {
			return nil, errors.New("too many review options")
		}
		seen := make(map[string]bool, len(review.Options))
		options = make([]ApprovalReviewOption, 0, len(review.Options))
		for _, opt := range review.Options {
			id := strings.TrimSpace(opt.ID)
			label := strings.TrimSpace(opt.Label)
			if id == "" || len(id) > maxMatchLen || !utf8.ValidString(id) || redact.Clean(id) != id || seen[id] {
				return nil, errors.New("invalid review option id")
			}
			if label == "" || len(label) > 512 || !utf8.ValidString(label) || redact.Clean(label) != label {
				return nil, errors.New("invalid review option label")
			}
			seen[id] = true
			options = append(options, ApprovalReviewOption{ID: id, Label: label})
		}
	}
	var secretPrompt *ApprovalSecretPrompt
	if review.SecretPrompt != nil {
		label := strings.TrimSpace(review.SecretPrompt.Label)
		if label == "" || len(label) > 160 || !utf8.ValidString(label) || strings.ContainsAny(label, "\r\n") || redact.Clean(label) != label {
			return nil, errors.New("invalid review secret prompt label")
		}
		placeholder := strings.TrimSpace(review.SecretPrompt.Placeholder)
		if placeholder != "" {
			if len(placeholder) > 160 || !utf8.ValidString(placeholder) || strings.ContainsAny(placeholder, "\r\n") || redact.Clean(placeholder) != placeholder {
				return nil, errors.New("invalid review secret prompt placeholder")
			}
		}
		rawURL := strings.TrimSpace(review.SecretPrompt.URL)
		if rawURL != "" {
			if len(rawURL) > 2048 || !utf8.ValidString(rawURL) || strings.ContainsAny(rawURL, "\r\n") || redact.Clean(rawURL) != rawURL {
				return nil, errors.New("invalid review secret prompt url")
			}
			parsed, uerr := url.Parse(rawURL)
			if uerr != nil || parsed.Scheme != "https" || parsed.Host == "" {
				return nil, errors.New("review secret prompt url must be an https URL")
			}
		}
		delivery := strings.TrimSpace(review.SecretPrompt.Delivery)
		if delivery == "" {
			delivery = SecretDeliveryRef
		}
		if delivery != SecretDeliveryRef && delivery != SecretDeliveryFile {
			return nil, errors.New("invalid review secret prompt delivery")
		}
		secretPrompt = &ApprovalSecretPrompt{
			Label:       label,
			Placeholder: placeholder,
			URL:         rawURL,
			Delivery:    delivery,
		}
	}
	// Normalize a copy: caller-owned text and the original generated offsets
	// remain available for proving exactly what the reviewer will see.
	return &ApprovalReview{
		Tool:            review.Tool,
		Text:            text,
		SecurityWarning: warning,
		Options:         options,
		SecretPrompt:    secretPrompt,
	}, nil
}

func storedApprovalReview(rec model.Record) *ApprovalReview {
	text := rec.String(colApprovalReview)
	if text == "" {
		return nil
	}
	var review *ApprovalReview
	if json.Unmarshal([]byte(text), &review) != nil {
		return nil
	}
	return review
}

func validApprovalOptionID(id string) bool {
	return id != "" && len(id) <= maxMatchLen && utf8.ValidString(id) && redact.Clean(id) == id
}
