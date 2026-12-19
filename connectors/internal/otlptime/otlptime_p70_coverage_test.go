// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package otlptime

import (
	"math"
	"testing"
	"time"
)

func TestSenderSubSecondAndLeapYearNanosecondsP70(t *testing.T) {
	leap := time.Date(2024, time.February, 29, 23, 59, 59, 999_999_999, time.UTC)
	cases := []struct {
		name string
		ns   uint64
		want int64
	}{
		{name: "one_nanosecond", ns: 1, want: 1},
		{name: "sub_second_max", ns: 999_999_999, want: 999_999_999},
		{name: "leap_day_end", ns: uint64(leap.UnixNano()), want: leap.UnixNano()},
		{name: "max_int64_minus_one", ns: math.MaxInt64 - 1, want: math.MaxInt64 - 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := Sender(tc.ns)
			if !ok {
				t.Fatalf("Sender(%d) ok = false, want true", tc.ns)
			}
			if got.Location() != time.UTC {
				t.Errorf("Sender(%d) location = %v, want UTC", tc.ns, got.Location())
			}
			if got.UnixNano() != tc.want {
				t.Errorf("Sender(%d).UnixNano() = %d, want %d", tc.ns, got.UnixNano(), tc.want)
			}
		})
	}
}

func TestSenderOverflowRangeAboveMaxInt64P70(t *testing.T) {
	overflows := []uint64{
		math.MaxInt64 + 1,
		math.MaxInt64 + 1000,
		(1 << 63) | 1,
		math.MaxUint64 - 1,
		math.MaxUint64,
	}
	for _, ns := range overflows {
		got, ok := Sender(ns)
		if ok {
			t.Errorf("Sender(%d) ok = true, want false", ns)
		}
		if !got.IsZero() {
			t.Errorf("Sender(%d) = %v, want zero time", ns, got)
		}
	}
}

func TestStampEqualInstantAndOneNanosecondSkewP70(t *testing.T) {
	now := time.Date(2026, time.July, 15, 12, 30, 0, 500, time.UTC)

	if got := Stamp(now, now); !got.Equal(now) {
		t.Errorf("Stamp(now, now) = %v, want %v", got, now)
	}
	past := now.Add(-time.Nanosecond)
	if got := Stamp(past, now); !got.Equal(past) {
		t.Errorf("Stamp(now-1ns, now) = %v, want %v", got, past)
	}
	future := now.Add(time.Nanosecond)
	if got := Stamp(future, now); !got.Equal(now) {
		t.Errorf("Stamp(now+1ns, now) = %v, want %v", got, now)
	}
}

func TestStampZeroNowBehaviorP70(t *testing.T) {
	var zero time.Time
	pos := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)

	if got := Stamp(pos, zero); !got.IsZero() {
		t.Errorf("Stamp(pos, zero) = %v, want zero time", got)
	}
	if got := Stamp(zero, zero); !got.IsZero() {
		t.Errorf("Stamp(zero, zero) = %v, want zero time", got)
	}
	beforeYearOne := time.Date(0, time.December, 31, 23, 59, 59, 0, time.UTC)
	if got := Stamp(beforeYearOne, zero); !got.Equal(beforeYearOne) {
		t.Errorf("Stamp(beforeYearOne, zero) = %v, want %v", got, beforeYearOne)
	}
}

func TestSenderStampMonotonicSequenceClampP70(t *testing.T) {
	now := time.Date(2026, time.November, 10, 8, 0, 0, 0, time.UTC)
	earlier := now.Add(-10 * time.Minute)
	laterFuture := now.Add(5 * time.Minute)

	inputs := []struct {
		raw  uint64
		want time.Time
	}{
		{raw: 0, want: now},
		{raw: uint64(earlier.UnixNano()), want: earlier},
		{raw: uint64(now.UnixNano()), want: now},
		{raw: uint64(laterFuture.UnixNano()), want: now},
		{raw: math.MaxUint64, want: now},
	}

	for i, tc := range inputs {
		ts, _ := Sender(tc.raw)
		got := Stamp(ts, now)
		if got.After(now) {
			t.Fatalf("case %d: Stamp(%v, %v) = %v exceeds now", i, ts, now, got)
		}
		if !got.Equal(tc.want) {
			t.Errorf("case %d: got %v, want %v", i, got, tc.want)
		}
	}
}
