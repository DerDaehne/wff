// Package analyze derives training load (NP, IF, TSS, CTL/ATL/TSB) and tells riders in words what it means.
package analyze

import "math"

type PowerMetrics struct {
	NormalizedPowerWatts float64
	IntensityFactor      float64
	TSS                  float64
}

// NormalizedPower expects 1 Hz samples; under 30 of them it degrades to the plain average.
func NormalizedPower(powerWatts []float64) float64 {
	n := len(powerWatts)
	if n == 0 {
		return 0
	}
	window := 30
	if window > n {
		window = n
	}

	var sumFourthPower, windowSum float64
	var count int
	for i, p := range powerWatts {
		windowSum += p
		if i >= window {
			windowSum -= powerWatts[i-window]
		}
		if i >= window-1 {
			avg := windowSum / float64(window)
			sumFourthPower += avg * avg * avg * avg
			count++
		}
	}
	if count == 0 {
		return 0
	}
	return math.Pow(sumFourthPower/float64(count), 0.25)
}

// ComputePowerMetrics is nil without data or FTP; durationSeconds must be moving time: elapsed inflates TSS.
func ComputePowerMetrics(powerWatts []float64, durationSeconds int, ftpWatts int) *PowerMetrics {
	if len(powerWatts) == 0 || ftpWatts <= 0 || durationSeconds <= 0 {
		return nil
	}
	np := NormalizedPower(powerWatts)
	ftp := float64(ftpWatts)
	ifactor := np / ftp
	tss := float64(durationSeconds) * np * ifactor / (ftp * 3600) * 100
	return &PowerMetrics{NormalizedPowerWatts: np, IntensityFactor: ifactor, TSS: tss}
}
