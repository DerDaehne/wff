package analyze

import (
	"fmt"
	"math"
)

// Efficiency is output per heartbeat (EF) and how far it fell in the ride's second half (decoupling).
type Efficiency struct {
	// Factor is unitless on purpose: it only compares against the same rider's other rides.
	Factor float64
	// DecouplingPct is how far Factor fell from the first half to the second; positive means it fell.
	DecouplingPct float64
	// FromPower: NP per beat; speed per beat is the weaker variant, skewed by wind and gradient.
	FromPower bool
}

const (
	// efficiencyMinSeconds: under half an hour the second half says nothing about endurance.
	efficiencyMinSeconds = 1800
	// efficiencyMaxIF: above it the ride was not aerobic; decoupling is read on steady rides below threshold.
	efficiencyMaxIF = 0.85
	// efficiencyMaxVariability: NP/avg above it is an interval-like ride whose halves are different workouts.
	efficiencyMaxVariability = 1.10
	// decouplingThresholdPct: above this drop-off the endurance gave out; below it is normal drift.
	decouplingThresholdPct = 5.0
)

// aerobicMaxIF differs by scale, not opinion: an easy hour is IF 0.65 on power but 0.88 on pulse.
func aerobicMaxIF(fromPower bool) float64 {
	if fromPower {
		return efficiencyMaxIF
	}
	return aerobicMaxRatioHR
}

// EffortSample is one reading; speed stands in for power without a power meter.
type EffortSample struct {
	Seconds      float64
	PowerWatts   *float64
	SpeedMps     *float64
	HeartRateBpm *float64
}

// EfficiencyOf refuses outside steady aerobic rides: an interval's decoupling would read as a verdict.
func EfficiencyOf(samples []EffortSample, intensityFactor *float64, variability float64) (Efficiency, bool) {
	var total float64
	for _, s := range samples {
		total += s.Seconds
	}
	if total < efficiencyMinSeconds {
		return Efficiency{}, false
	}
	if variability > efficiencyMaxVariability {
		return Efficiency{}, false
	}

	usesPower := false
	for _, s := range samples {
		if s.PowerWatts != nil {
			usesPower = true
			break
		}
	}
	if intensityFactor != nil && *intensityFactor > aerobicMaxIF(usesPower) {
		return Efficiency{}, false
	}

	half := total / 2
	first, second := splitAt(samples, half)

	firstEF, ok1 := factorOf(first)
	secondEF, ok2 := factorOf(second)
	wholeEF, ok := factorOf(samples)
	if !ok || !ok1 || !ok2 || firstEF == 0 {
		return Efficiency{}, false
	}

	return Efficiency{
		Factor:        wholeEF,
		DecouplingPct: (firstEF - secondEF) / firstEF * 100,
		FromPower:     usesPower,
	}, true
}

// splitAt divides at elapsed time, not at a sample index: sampling intervals vary.
func splitAt(samples []EffortSample, seconds float64) (first, second []EffortSample) {
	var elapsed float64
	for i, s := range samples {
		elapsed += s.Seconds
		if elapsed >= seconds {
			return samples[:i+1], samples[i+1:]
		}
	}
	return samples, nil
}

// factorOf is time-weighted output per beat; samples missing either side are skipped, not counted as zero.
func factorOf(samples []EffortSample) (float64, bool) {
	var outputSum, hrSum, seconds float64
	for _, s := range samples {
		if s.HeartRateBpm == nil || *s.HeartRateBpm <= 0 {
			continue
		}
		output := 0.0
		switch {
		case s.PowerWatts != nil:
			output = *s.PowerWatts
		case s.SpeedMps != nil:
			output = *s.SpeedMps
		default:
			continue
		}
		outputSum += output * s.Seconds
		hrSum += *s.HeartRateBpm * s.Seconds
		seconds += s.Seconds
	}
	if seconds == 0 || hrSum == 0 {
		return 0, false
	}
	avgOutput := outputSum / seconds
	avgHR := hrSum / seconds
	if avgHR <= 0 {
		return 0, false
	}
	return avgOutput / avgHR, true
}

// efficiencyStatement words the decoupling: it is the half a rider can act on.
func efficiencyStatement(e Efficiency) Statement {
	source := "aus Tempo und Puls"
	if e.FromPower {
		source = "aus Leistung und Puls"
	}

	var text string
	switch d := e.DecouplingPct; {
	case d <= decouplingThresholdPct:
		text = "Du hast diese Fahrt bis zum Schluss gleichmäßig durchgezogen — dein Puls ist gegen " +
			"Ende nicht davongelaufen. Das ist das Zeichen einer belastbaren Grundlage."
	case d <= 10:
		text = "Gegen Ende der Fahrt hat dein Puls für dasselbe Tempo etwas mehr arbeiten müssen. " +
			"Ein bisschen davon ist normal; deutlich mehr wäre ein Zeichen, dass die Grundlage noch fehlt."
	default:
		text = "Gegen Ende der Fahrt ist dein Puls für dasselbe Tempo klar nach oben gewandert. " +
			"Genau da endet gerade deine Ausdauer — mit längeren, ruhigen Fahrten verschiebt sich diese " +
			"Grenze nach hinten."
	}

	return Statement{
		Text:   text,
		Metric: fmt.Sprintf("%s %% Abfall in der zweiten Hälfte · %s", decimal(math.Abs(e.DecouplingPct), 1), source),
		Metrics: []Stat{
			{Value: decimal(math.Abs(e.DecouplingPct), 1), Unit: "%", Label: "Abfall in der 2. Hälfte"},
		},
		Kind: "endurance",
	}
}
