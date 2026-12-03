// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package trialstats summarizes repeated evaluation trials over one set of cases:
// pass@1, pass@k and pass^k, each with its 95% Wilson score interval
// (docs/EVAL-METHODOLOGY.md), and the 95% Student t interval of a sample mean. It is
// pure and deterministic. The evaluation module
// computes its pass-rate intervals with it, and the evals command line summarizes the
// trials it ran against a server with it, in every build.
package trialstats

import (
	"fmt"
	"math"
)

// Z95 is the two-sided 95% normal critical value.
const Z95 = 1.959963985

// Interval is a 95% confidence interval.
type Interval struct {
	Lo float64 `json:"lo"`
	Hi float64 `json:"hi"`
}

// Wilson95 returns the 95% Wilson score interval for successes/n. n<=0 yields the
// degenerate full interval [0,1], the honest "no information" answer.
func Wilson95(successes, n int) (lo, hi float64) {
	if n <= 0 {
		return 0, 1
	}
	nf := float64(n)
	p := float64(successes) / nf
	z2 := Z95 * Z95
	denom := 1 + z2/nf
	center := (p + z2/(2*nf)) / denom
	half := Z95 / denom * math.Sqrt(p*(1-p)/nf+z2/(4*nf*nf))
	lo = center - half
	hi = center + half
	if lo < 0 {
		lo = 0
	}
	if hi > 1 {
		hi = 1
	}
	return lo, hi
}

// tCritical95 returns the two-sided 95% Student t critical value for df degrees of
// freedom (a fixed table — no dependency, fully deterministic). df beyond the table
// converges to the normal value.
func tCritical95(df int) float64 {
	table := []float64{
		12.706, 4.303, 3.182, 2.776, 2.571, 2.447, 2.365, 2.306, 2.262, 2.228, // 1..10
		2.201, 2.179, 2.160, 2.145, 2.131, 2.120, 2.110, 2.101, 2.093, 2.086, // 11..20
		2.080, 2.074, 2.069, 2.064, 2.060, 2.056, 2.052, 2.048, 2.045, 2.042, // 21..30
	}
	switch {
	case df <= 0:
		return math.NaN()
	case df <= len(table):
		return table[df-1]
	case df <= 40:
		return 2.021
	case df <= 60:
		return 2.000
	case df <= 120:
		return 1.980
	default:
		return Z95
	}
}

// TInterval95 returns the sample mean of values and the half-width of its 95% Student t
// interval. ok is false when n < 2 (a single observation carries no spread
// information).
func TInterval95(values []float64) (mean, half float64, ok bool) {
	n := len(values)
	if n < 2 {
		return 0, 0, false
	}
	var sum float64
	for _, v := range values {
		sum += v
	}
	mean = sum / float64(n)
	var ss float64
	for _, v := range values {
		d := v - mean
		ss += d * d
	}
	sd := math.Sqrt(ss / float64(n-1))
	return mean, tCritical95(n-1) * sd / math.Sqrt(float64(n)), true
}

// MeanInterval95 is the sample mean of values with its 95% Student t interval, not
// clamped: it serves counts, tokens and money as well as scores. ok is false when
// len(values) < 2.
func MeanInterval95(values []float64) (mean, lo, hi float64, ok bool) {
	mean, half, ok := TInterval95(values)
	if !ok {
		return 0, 0, 0, false
	}
	return mean, mean - half, mean + half, true
}

// PassRateCI returns the 95% Wilson interval for passed/n, or nil when nothing was
// scored.
func PassRateCI(passed, n int) *Interval {
	if n <= 0 {
		return nil
	}
	lo, hi := Wilson95(passed, n)
	return &Interval{Lo: lo, Hi: hi}
}

// TrialReliability reports empirical case success across independent trials.
// Each interval uses cases as the denominator, rather than treating correlated
// attempts on the same case as independent observations.
type TrialReliability struct {
	PassAt1    float64   `json:"pass_at_1"`
	PassAtK    float64   `json:"pass_at_k"`
	PassPowK   float64   `json:"pass_pow_k"`
	PassAt1CI  *Interval `json:"pass_at_1_ci"`
	PassAtKCI  *Interval `json:"pass_at_k_ci"`
	PassPowKCI *Interval `json:"pass_pow_k_ci"`
}

// SummarizeTrials takes one complete vector of case verdicts per trial, with
// cases in the same order. Missing or unscored attempts must be false.
func SummarizeTrials(trials [][]bool) (TrialReliability, error) {
	if len(trials) == 0 || len(trials[0]) == 0 {
		return TrialReliability{}, fmt.Errorf("evals: no trial results")
	}
	n := len(trials[0])
	for _, trial := range trials {
		if len(trial) != n {
			return TrialReliability{}, fmt.Errorf("evals: incomplete trial results")
		}
	}
	first, anyTrial, allTrials := 0, 0, 0
	for i := 0; i < n; i++ {
		if trials[0][i] {
			first++
		}
		anyPassed, allPassed := false, true
		for _, trial := range trials {
			anyPassed = anyPassed || trial[i]
			allPassed = allPassed && trial[i]
		}
		if anyPassed {
			anyTrial++
		}
		if allPassed {
			allTrials++
		}
	}
	return TrialReliability{PassAt1: float64(first) / float64(n), PassAtK: float64(anyTrial) / float64(n), PassPowK: float64(allTrials) / float64(n),
		PassAt1CI: PassRateCI(first, n), PassAtKCI: PassRateCI(anyTrial, n), PassPowKCI: PassRateCI(allTrials, n)}, nil
}
