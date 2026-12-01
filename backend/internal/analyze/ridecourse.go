package analyze

import (
	"math"
	"time"

	"github.com/DerDaehne/wff/internal/enrich"
)

// CourseSample is one reading; samples without a position or elevation are skipped for geometry or grade.
type CourseSample struct {
	Time           time.Time
	Lat, Lon       *float64
	AltitudeMeters *float64
	SpeedMps       *float64
}

// WindBucket is one UTC hour's stored wind vector; enrich's per-hour headwind is not reused, see Course.
type WindBucket struct {
	Hour         time.Time
	SpeedMps     *float64
	DirectionDeg *float64
}

type CourseStats struct {
	// DistanceMeters is the GPS track's: the shares' denominator and a fallback, not the distance shown.
	DistanceMeters float64

	ElevationGainMeters float64
	ClimbDistanceShare  float64 // share of distance at >= climbGradePct
	SteepestGradePct    float64 // steepest sustained stretch, not a single spike
	HasTerrain          bool

	// BestClimb is nil unless the ride has a climb worth naming.
	BestClimb *Climb

	HeadwindShare  float64 // shares of DISTANCE, not of time or of samples
	TailwindShare  float64
	CrosswindShare float64
	// HeadwindOnClimbShare is the share of climbing distance ridden into the wind, the hardest combination.
	HeadwindOnClimbShare float64
	MeanWindSpeedMps     float64
	WindFromDeg          float64
	HasWind              bool
}

// Climb is one continuous ascent; its VAM needs only elevation and time and compares across rides and riders.
type Climb struct {
	DistanceMeters float64
	GainMeters     float64
	GradePct       float64
	Seconds        float64
	VAM            float64 // vertical metres per hour
}

// RelativePowerWkg is Ferrari's W/kg ≈ VAM / (200 + 10 × grade%); false below minGradeForPowerEstimate.
func (c Climb) RelativePowerWkg() (float64, bool) {
	if c.GradePct < minGradeForPowerEstimate || c.VAM <= 0 {
		return 0, false
	}
	return c.VAM / (200 + 10*c.GradePct), true
}

const (
	// Below these a rise in the road is no climb worth reporting.
	minClimbMeters     = 500
	minClimbGainMeters = 30
	// minGradeForPowerEstimate: Ferrari assumes gravity dominates; below ~5 % air resistance does.
	minGradeForPowerEstimate = 5.0

	// gradeWindowMeters smooths elevation: a 1 m barometric wobble over a 3 m step would read as 30 %.
	gradeWindowMeters = 100
	// sustainedClimbMeters: shorter stretches are a momentary kick, not the steepest ramp.
	sustainedClimbMeters = 200
	// climbGradePct is where uphill starts; below it the road just undulates.
	climbGradePct = 1.5
	// noticeableWindMps: below it the wind direction is noise, and "into the wind" would be dishonest.
	noticeableWindMps = 1.5
	// headwindCos: into or with the wind within 60° of head-on, a projection of at least half its strength.
	headwindCos = 0.5
)

// Course projects each hour's wind on every segment's heading: per hour, an out-and-back averages to no wind.
func Course(samples []CourseSample, winds []WindBucket) CourseStats {
	var stats CourseStats

	// ponytail: no cache, a few thousand samples per request; materialise if ride detail ever gets hot.
	segments := buildSegments(samples)
	if len(segments) == 0 {
		return stats
	}
	for _, s := range segments {
		stats.DistanceMeters += s.meters
	}

	wind := windAlongSegments(segments, windBucketsByHour(winds))
	stats.HasWind = wind.measured
	if stats.DistanceMeters > 0 && stats.HasWind {
		stats.HeadwindShare = wind.headMeters / stats.DistanceMeters
		stats.TailwindShare = wind.tailMeters / stats.DistanceMeters
		stats.CrosswindShare = wind.crossMeters / stats.DistanceMeters
		stats.MeanWindSpeedMps, stats.WindFromDeg = meanWind(winds)
	}

	// Terrain needs elevation, which plenty of devices don't record.
	if windows := buildGradeWindows(segments); len(windows) > 0 {
		stats.addTerrain(windows)
	}
	return stats
}

func windBucketsByHour(winds []WindBucket) map[time.Time]WindBucket {
	windByHour := map[time.Time]WindBucket{}
	for _, w := range winds {
		windByHour[w.Hour.UTC().Truncate(time.Hour)] = w
	}
	return windByHour
}

// meanWind averages the buckets that have both speed and direction; zero without any.
func meanWind(winds []WindBucket) (speedMps, fromDeg float64) {
	var windSpeedSum, windDirSinSum, windDirCosSum float64
	var windSampleCount int
	for _, w := range winds {
		if w.SpeedMps == nil || w.DirectionDeg == nil {
			continue
		}
		windSpeedSum += *w.SpeedMps
		// Average unit vectors: the arithmetic mean of 350° and 10° is 180°, the exact opposite.
		rad := *w.DirectionDeg * math.Pi / 180
		windDirSinSum += math.Sin(rad)
		windDirCosSum += math.Cos(rad)
		windSampleCount++
	}
	// Divide by the buckets with data, not len(winds): missing weather would understate the mean.
	if windSampleCount == 0 {
		return 0, 0
	}
	return windSpeedSum / float64(windSampleCount),
		math.Mod(math.Atan2(windDirSinSum, windDirCosSum)*180/math.Pi+360, 360)
}

// windDistances is how far a ride went into, with and across a noticeable wind.
type windDistances struct {
	headMeters, tailMeters, crossMeters float64
	measured                            bool
}

// windAlongSegments sorts each segment by the wind of its hour and marks the ones ridden into it.
func windAlongSegments(segments []segment, windByHour map[time.Time]WindBucket) windDistances {
	var d windDistances
	for i := range segments {
		s := &segments[i]
		cos, ok := windAlong(*s, windByHour)
		if !ok {
			continue
		}
		d.measured = true
		switch {
		case cos >= headwindCos:
			d.headMeters += s.meters
			s.intoWind = true
		case cos <= -headwindCos:
			d.tailMeters += s.meters
		default:
			d.crossMeters += s.meters
		}
	}
	return d
}

// windAlong is the cosine between the segment's heading and a noticeable wind of its hour.
func windAlong(s segment, windByHour map[time.Time]WindBucket) (float64, bool) {
	wind, ok := windByHour[s.time.UTC().Truncate(time.Hour)]
	noticeable := ok && wind.SpeedMps != nil && *wind.SpeedMps >= noticeableWindMps
	if !noticeable {
		return 0, false
	}
	bearing := s.bearing
	component := enrich.HeadwindComponent(&bearing, wind.DirectionDeg, wind.SpeedMps)
	if component == nil {
		return 0, false
	}
	return *component / *wind.SpeedMps, true
}

// addTerrain fills in climbing, steepness and the best climb from the grade windows.
func (stats *CourseStats) addTerrain(windows []gradeWindow) {
	stats.HasTerrain = true
	var climbDistance, headwindClimbDistance float64
	for _, w := range windows {
		if w.gainMeters > 0 {
			stats.ElevationGainMeters += w.gainMeters
		}
		if w.gradePct >= climbGradePct {
			climbDistance += w.meters
			headwindClimbDistance += w.intoWindMeters
		}
	}
	if stats.DistanceMeters > 0 {
		stats.ClimbDistanceShare = climbDistance / stats.DistanceMeters
	}
	if climbDistance > 0 {
		stats.HeadwindOnClimbShare = headwindClimbDistance / climbDistance
	}
	stats.SteepestGradePct = steepestSustainedGrade(windows)
	stats.BestClimb = bestClimb(windows)
}

type segment struct {
	time     time.Time
	seconds  float64
	meters   float64
	bearing  float64
	altFrom  *float64
	altTo    *float64
	intoWind bool
}

func buildSegments(samples []CourseSample) []segment {
	var segments []segment
	var prev *CourseSample
	for i := range samples {
		s := samples[i]
		if s.Lat == nil || s.Lon == nil {
			continue
		}
		if seg, moved := segmentBetween(prev, s); moved {
			segments = append(segments, seg)
		}
		sample := s
		prev = &sample
	}
	return segments
}

// segmentBetween is the step from prev to s; moved is false without a prev or for GPS jitter.
func segmentBetween(prev *CourseSample, s CourseSample) (seg segment, moved bool) {
	if prev == nil {
		return segment{}, false
	}
	meters := haversineMeters(*prev.Lat, *prev.Lon, *s.Lat, *s.Lon)
	seconds := s.Time.Sub(prev.Time).Seconds()
	// A gap of minutes is a stop: counted, it would drag a climb's VAM down to nothing.
	if seconds < 0 || seconds > 60 {
		seconds = 0
	}
	seg = segment{
		time:    prev.Time,
		seconds: seconds,
		meters:  meters,
		bearing: enrich.BearingDeg(*prev.Lat, *prev.Lon, *s.Lat, *s.Lon),
		altFrom: prev.AltitudeMeters,
		altTo:   s.AltitudeMeters,
	}
	// Sub-metre steps are GPS jitter: their random bearing would smear the wind shares.
	return seg, meters >= 1
}

type gradeWindow struct {
	meters         float64
	seconds        float64
	gainMeters     float64
	gradePct       float64
	intoWindMeters float64
}

// buildGradeWindows grades ~gradeWindowMeters chunks; none without recorded elevation.
func buildGradeWindows(segments []segment) []gradeWindow {
	var windows []gradeWindow
	var open gradeWindow
	var start *float64
	var end *float64

	flush := func() {
		if open.meters <= 0 || start == nil || end == nil {
			open, start, end = gradeWindow{}, nil, nil
			return
		}
		open.gainMeters = *end - *start
		open.gradePct = open.gainMeters / open.meters * 100
		windows = append(windows, open)
		open, start, end = gradeWindow{}, nil, nil
	}

	for _, s := range segments {
		if s.altFrom == nil || s.altTo == nil {
			continue
		}
		if start == nil {
			start = s.altFrom
		}
		end = s.altTo
		open.meters += s.meters
		open.seconds += s.seconds
		if s.intoWind {
			open.intoWindMeters += s.meters
		}
		if open.meters >= gradeWindowMeters {
			flush()
		}
	}
	flush()
	return windows
}

// bestClimb scores runs of uphill windows by height gained; one flat window inside a climb doesn't end it.
func bestClimb(windows []gradeWindow) *Climb {
	var best *Climb
	var run gradeWindow
	flatWindows := 0

	closeRun := func() {
		if run.meters >= minClimbMeters && run.gainMeters >= minClimbGainMeters && run.seconds > 0 {
			climb := Climb{
				DistanceMeters: run.meters,
				GainMeters:     run.gainMeters,
				GradePct:       run.gainMeters / run.meters * 100,
				Seconds:        run.seconds,
				VAM:            run.gainMeters / (run.seconds / 3600),
			}
			if best == nil || climb.GainMeters > best.GainMeters {
				best = &climb
			}
		}
		run, flatWindows = gradeWindow{}, 0
	}

	for _, w := range windows {
		if w.gradePct >= climbGradePct {
			run.meters += w.meters
			run.seconds += w.seconds
			run.gainMeters += w.gainMeters
			flatWindows = 0
			continue
		}
		if run.meters > 0 && w.gradePct > -1 && flatWindows == 0 {
			// One level stretch inside the climb: carry it along.
			run.meters += w.meters
			run.seconds += w.seconds
			run.gainMeters += w.gainMeters
			flatWindows++
			continue
		}
		closeRun()
	}
	closeRun()
	return best
}

// steepestSustainedGrade ignores stretches under sustainedClimbMeters, so a steep driveway can't win.
func steepestSustainedGrade(windows []gradeWindow) float64 {
	steepest := 0.0
	for i := range windows {
		if grade, ok := sustainedGradeFrom(windows[i:]); ok && grade > steepest {
			steepest = grade
		}
	}
	return steepest
}

// sustainedGradeFrom is the grade of the first sustainedClimbMeters from the first window on.
func sustainedGradeFrom(windows []gradeWindow) (float64, bool) {
	var meters, gain float64
	for _, w := range windows {
		meters += w.meters
		gain += w.gainMeters
		if meters >= sustainedClimbMeters {
			return gain / meters * 100, true
		}
	}
	return 0, false
}

func haversineMeters(lat1, lon1, lat2, lon2 float64) float64 {
	const earthRadius = 6371000.0
	φ1, φ2 := lat1*math.Pi/180, lat2*math.Pi/180
	Δφ := φ2 - φ1
	Δλ := (lon2 - lon1) * math.Pi / 180
	a := math.Sin(Δφ/2)*math.Sin(Δφ/2) + math.Cos(φ1)*math.Cos(φ2)*math.Sin(Δλ/2)*math.Sin(Δλ/2)
	return 2 * earthRadius * math.Asin(math.Min(1, math.Sqrt(a)))
}

// compassName turns a wind direction into the German name of where it comes from.
func compassName(deg float64) string {
	names := []string{
		"Norden", "Nordosten", "Osten", "Südosten",
		"Süden", "Südwesten", "Westen", "Nordwesten",
	}
	return names[int(math.Mod(deg+22.5+360, 360)/45)]
}
