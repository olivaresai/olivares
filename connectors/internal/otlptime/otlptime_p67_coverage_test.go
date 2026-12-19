// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package otlptime

import (
	"math"
	"sync"
	"testing"
	"time"
)

func TestSenderReturnsUTCTimeAndExactNanosecondsP67(t *testing.T) {
	ref := time.Date(2026, 11, 18, 9, 30, 45, 123456789, time.UTC)
	cases := []struct {
		name     string
		unixNano uint64
		wantOK   bool
		wantTime time.Time
	}{
		{name: "zero_unset", unixNano: 0, wantOK: false},
		{name: "one_nanosecond", unixNano: 1, wantOK: true, wantTime: time.Unix(0, 1).UTC()},
		{name: "reference_2026", unixNano: uint64(ref.UnixNano()), wantOK: true, wantTime: ref},
		{name: "max_int64", unixNano: math.MaxInt64, wantOK: true, wantTime: time.Unix(0, math.MaxInt64).UTC()},
		{name: "max_int64_plus_one", unixNano: math.MaxInt64 + 1, wantOK: false},
		{name: "max_uint64", unixNano: math.MaxUint64, wantOK: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := Sender(tc.unixNano)
			if ok != tc.wantOK {
				t.Fatalf("Sender(%d) ok = %v, want %v", tc.unixNano, ok, tc.wantOK)
			}
			if !tc.wantOK {
				if !got.IsZero() {
					t.Fatalf("Sender(%d) returned non-zero time %v on !ok", tc.unixNano, got)
				}
				return
			}
			if got.Location() != time.UTC {
				t.Errorf("Sender(%d) location = %v, want UTC", tc.unixNano, got.Location())
			}
			if !got.Equal(tc.wantTime) || got.UnixNano() != tc.wantTime.UnixNano() {
				t.Errorf("Sender(%d) = %v, want %v", tc.unixNano, got, tc.wantTime)
			}
		})
	}
}

func TestSenderComposedWithStampHandlesUnsetAndOverflowP67(t *testing.T) {
	now := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	past := now.Add(-5 * time.Minute)
	future := now.Add(5 * time.Minute)

	cases := []struct {
		name     string
		unixNano uint64
		want     time.Time
	}{
		{name: "unset_zero", unixNano: 0, want: now},
		{name: "overflow_min", unixNano: math.MaxInt64 + 1, want: now},
		{name: "overflow_max", unixNano: math.MaxUint64, want: now},
		{name: "future_clamped", unixNano: uint64(future.UnixNano()), want: now},
		{name: "equal_kept", unixNano: uint64(now.UnixNano()), want: now},
		{name: "past_kept", unixNano: uint64(past.UnixNano()), want: past},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			senderTime, _ := Sender(tc.unixNano)
			got := Stamp(senderTime, now)
			if !got.Equal(tc.want) {
				t.Errorf("Stamp(Sender(%d), now) = %v, want %v", tc.unixNano, got, tc.want)
			}
		})
	}
}

func TestStampHandlesNonUTCLocationsAndMonotonicReadingsP67(t *testing.T) {
	plusTwo := time.FixedZone("UTC+2", 2*60*60)
	nowUTC := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	sameInstantPlusTwo := nowUTC.In(plusTwo)
	earlierPlusTwo := nowUTC.Add(-time.Second).In(plusTwo)
	laterPlusTwo := nowUTC.Add(time.Nanosecond).In(plusTwo)

	if got := Stamp(sameInstantPlusTwo, nowUTC); !got.Equal(nowUTC) {
		t.Errorf("equal instant in non-UTC zone: got %v, want %v", got, nowUTC)
	}
	if got := Stamp(earlierPlusTwo, nowUTC); !got.Equal(earlierPlusTwo) {
		t.Errorf("earlier instant in non-UTC zone: got %v, want %v", got, earlierPlusTwo)
	}
	if got := Stamp(laterPlusTwo, nowUTC); !got.Equal(nowUTC) {
		t.Errorf("later instant in non-UTC zone: got %v, want %v", got, nowUTC)
	}

	// Verify monotonic clock readings do not invert past/future ordering.
	liveNow := time.Now()
	livePast := liveNow.Add(-time.Millisecond)
	liveFuture := liveNow.Add(time.Millisecond)
	if got := Stamp(livePast, liveNow); !got.Equal(livePast) {
		t.Errorf("monotonic past: got %v, want %v", got, livePast)
	}
	if got := Stamp(liveFuture, liveNow); !got.Equal(liveNow) {
		t.Errorf("monotonic future: got %v, want %v", got, liveNow)
	}
}

func TestStampPreEpochAndBoundaryTimesP67(t *testing.T) {
	now := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	preEpoch := time.Date(1969, 12, 31, 23, 59, 59, 0, time.UTC)

	if got := Stamp(preEpoch, now); !got.Equal(preEpoch) {
		t.Errorf("pre-epoch timestamp should be preserved as not after now: got %v, want %v", got, preEpoch)
	}
	if got := Stamp(time.Time{}, now); !got.Equal(now) {
		t.Errorf("zero timestamp should return now: got %v, want %v", got, now)
	}
	if got := Stamp(now, now); !got.Equal(now) {
		t.Errorf("equal timestamp should return now: got %v, want %v", got, now)
	}
}

func TestSenderAndStampConcurrentDeterminismP67(t *testing.T) {
	now := time.Date(2026, 11, 18, 15, 0, 0, 0, time.UTC)
	past := now.Add(-10 * time.Second)
	future := now.Add(10 * time.Second)

	inputs := []struct {
		ns     uint64
		wantOK bool
		want   time.Time
	}{
		{0, false, now},
		{uint64(past.UnixNano()), true, past},
		{uint64(now.UnixNano()), true, now},
		{uint64(future.UnixNano()), true, now},
		{math.MaxInt64, true, now},
		{math.MaxInt64 + 1, false, now},
		{math.MaxUint64, false, now},
	}

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				for _, in := range inputs {
					ts, ok := Sender(in.ns)
					if ok != in.wantOK {
						t.Errorf("Sender(%d) ok = %v, want %v", in.ns, ok, in.wantOK)
					}
					if stamped := Stamp(ts, now); !stamped.Equal(in.want) {
						t.Errorf("Stamp(Sender(%d), now) = %v, want %v", in.ns, stamped, in.want)
					}
				}
			}
		}()
	}
	wg.Wait()
}
