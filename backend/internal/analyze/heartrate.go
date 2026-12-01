package analyze

import "math"

// MaxSampleGapSeconds: a longer gap is a stop; every time-weighted figure uses it so ride lengths agree.
const MaxSampleGapSeconds = 60

// HRMetrics is the pulse-based IF and TSS, for rides without any power data.
type HRMetrics struct {
	IntensityFactor float64
	TSS             float64
}

// HRPoint is one pulse reading and the seconds it stands for.
type HRPoint struct {
	Bpm     float64
	Seconds float64
}

// ComputeHRMetrics: TSS = hours × IF² × 100 with IF = pulse/LTHR, the power formula with NP/FTP replaced.
func ComputeHRMetrics(trace []HRPoint, lthrBpm int) *HRMetrics {
	if lthrBpm <= 0 {
		return nil
	}
	// ponytail: no 30 s smoothing like NP; pulse lags anyway, so smooth first if short attacks must show.
	var seconds, weighted float64
	for _, p := range trace {
		if p.Bpm <= 0 || p.Seconds <= 0 {
			continue
		}
		ratio := p.Bpm / float64(lthrBpm)
		// Squares per sample: intervals score above their average pulse, a steady ride as its average would.
		weighted += ratio * ratio * p.Seconds
		seconds += p.Seconds
	}
	if seconds <= 0 {
		return nil
	}

	// RMS of the ratio, the steady intensity that costs the same; a plain average would contradict the TSS.
	ifactor := math.Sqrt(weighted / seconds)
	return &HRMetrics{
		IntensityFactor: ifactor,
		TSS:             seconds / 3600 * ifactor * ifactor * 100,
	}
}
