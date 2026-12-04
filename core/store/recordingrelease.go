// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package store

import (
	"context"
	"errors"

	"github.com/olivaresai/olivares/core/model"
)

// The reasons a recording's frames are released: its retention policy's purge, or a
// person's request. The vocabulary is closed in the store and in the database alike.
const (
	RecordingReleaseRetention = "retention"
	RecordingReleaseRequest   = "request"
)

// RecordingRelease names one sealed recording whose frames are released.
type RecordingRelease struct {
	// Session is the recording session (kind recording.session) in the scope's tenant.
	Session model.ID
	// SealDigest is its sealed chain tip, 64 lowercase hexadecimal digits: the release
	// proceeds only when it is the tip the session was sealed with.
	SealDigest string
	// Actor and ActorKind (model.ActorUser or model.ActorSystem) are who releases it.
	Actor     string
	ActorKind string
	// Reason is RecordingReleaseRetention or RecordingReleaseRequest.
	Reason string
}

// RecordingFrameReleaser is the one way a recorded frame leaves the store. A tenant Scope
// that offers it releases the frames of a whole sealed recording: never while a legal hold
// covers the recording, only with the tip it was sealed with, keeping the session row and its
// seal, and appending one ledger entry that carries the seal digest. It returns how many
// frames it released; anything it refuses changes nothing.
type RecordingFrameReleaser interface {
	ReleaseRecordingFrames(ctx context.Context, release RecordingRelease) (int64, error)
}

// ErrRecordingFramesAlreadyReleased is a second release of one recording session. A retention
// sweep that meets it lost a race with another release and skips the recording.
var ErrRecordingFramesAlreadyReleased = errors.New("the recording session's frames are already released")

// ReleasableRecording is one sealed recording whose frames the store still holds.
type ReleasableRecording struct {
	Session model.ID
	// SealDigest is the chain tip the session was sealed with: the digest a release names.
	SealDigest string
	// SealedAt is the canonical timestamp of the seal.
	SealedAt string
	// SubjectUser and Cred are the recorded person and the credential the session anchors on:
	// what a legal hold on a user or a session names.
	SubjectUser string
	Cred        string
}

// MaxReleasableRecordings bounds one listing of ReleasableRecordings.
const MaxReleasableRecordings = 1000

// RecordingReleaseCandidates lists, in a tenant Scope, the sealed recordings sealed before a
// cutoff whose frames are not yet released, in session id order after `after` (zero: from
// the first), at most limit (1 to MaxReleasableRecordings). A recording already released is
// never listed again, so a retention sweep examines each recording once.
type RecordingReleaseCandidates interface {
	ReleasableRecordings(ctx context.Context, sealedBefore model.Timestamp, after model.ID, limit int) ([]ReleasableRecording, error)
}

// RecordingReleaseRecord is the release of one recording's frames, as the store keeps it.
type RecordingReleaseRecord struct {
	// SealDigest is the chain tip the recording was sealed with.
	SealDigest string
	// Frames is how many frames the release removed.
	Frames int64
	// Actor released them, for Reason (RecordingReleaseRetention or RecordingReleaseRequest).
	Actor  string
	Reason string
	// ReleasedAt is the canonical timestamp of the release.
	ReleasedAt string
}

// RecordingReleaseReader reads, in a tenant Scope, the release of one recording's frames:
// found is false while the recording's frames are held.
type RecordingReleaseReader interface {
	RecordingReleaseOf(ctx context.Context, session model.ID) (release RecordingReleaseRecord, found bool, err error)
}
