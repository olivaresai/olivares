// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package trialstats

import (
	"math"
	"testing"
)

func approx(got, want, tol float64) bool { return math.Abs(got-want) <= tol }

func TestWilson95(t *testing.T) {
	// n=0: the honest "no information" interval.
	if lo, hi := Wilson95(0, 0); lo != 0 || hi != 1 {
		t.Errorf("n=0 = [%v,%v], want [0,1]", lo, hi)
	}
	// Hand-checked reference: 8/10 → Wilson 95% ≈ [0.4901, 0.9433].
	if lo, hi := Wilson95(8, 10); !approx(lo, 0.4901, 0.001) || !approx(hi, 0.9433, 0.001) {
		t.Errorf("8/10 = [%v,%v], want ≈[0.4901,0.9433]", lo, hi)
	}
	if lo, hi := Wilson95(10, 10); lo <= 0.6 || hi != 1 {
		t.Errorf("10/10 = [%v,%v], want lo>0.6 hi=1", lo, hi)
	}
	if ci := PassRateCI(3, 0); ci != nil {
		t.Errorf("an empty population has an interval: %+v", ci)
	}
}

func TestSummarizeTrials(t *testing.T) {
	// Three cases over two trials: case 0 passes both, case 1 passes the second only,
	// case 2 passes neither. pass@1 counts the first trial, pass@k any trial, pass^k all.
	got, err := SummarizeTrials([][]bool{{true, false, false}, {true, true, false}})
	if err != nil {
		t.Fatal(err)
	}
	if !approx(got.PassAt1, 1.0/3, 1e-12) || !approx(got.PassAtK, 2.0/3, 1e-12) || !approx(got.PassPowK, 1.0/3, 1e-12) {
		t.Errorf("summary = %+v, want pass@1 1/3, pass@k 2/3, pass^k 1/3", got)
	}
	if got.PassAtKCI == nil || got.PassAtKCI.Lo > got.PassAtK || got.PassAtKCI.Hi < got.PassAtK {
		t.Errorf("pass@k interval %+v does not hold its estimate %v", got.PassAtKCI, got.PassAtK)
	}
	if _, err := SummarizeTrials(nil); err == nil {
		t.Error("no trials summarized without an error")
	}
	if _, err := SummarizeTrials([][]bool{{true, false}, {true}}); err == nil {
		t.Error("a trial with a missing case summarized without an error")
	}
}

// The mean's 95% Student t interval, hand-checked: {10,20,30} has mean 20 and sd 10, and
// t(2) = 4.303, so the half-width is 4.303*10/√3 ≈ 24.84. It is not clamped to [0,1]. One
// observation carries no spread, so it gives no interval; past the table the t value
// converges to the normal one.
func TestMeanInterval95(t *testing.T) {
	mean, lo, hi, ok := MeanInterval95([]float64{10, 20, 30})
	if !ok || !approx(mean, 20, 1e-9) || !approx(lo, -4.84, 0.01) || !approx(hi, 44.84, 0.01) {
		t.Errorf("{10,20,30} = mean %v [%v,%v] ok=%v, want 20 ≈[-4.84,44.84] true", mean, lo, hi, ok)
	}
	if _, _, _, ok := MeanInterval95([]float64{7}); ok {
		t.Error("n=1 must not yield an interval")
	}
	if m, half, ok := TInterval95([]float64{10, 20, 30}); !ok || !approx(m-half, lo, 1e-12) || !approx(m+half, hi, 1e-12) {
		t.Errorf("TInterval95 = %v ± %v, want the interval MeanInterval95 gives", m, half)
	}
	if got := tCritical95(1000); got != Z95 {
		t.Errorf("t critical value at df 1000 = %v, want the normal %v", got, Z95)
	}
}
