package analyze

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Story tells a ride in plain language, meaning first; wording and thresholds live here, in one place.
type Story struct {
	// Title names the kind of ride ("Zügige Tempofahrt"): the meaning, not the rubric.
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	// Stats lead the page, pre-formatted in German and split so the number sets large, the unit small.
	Stats []Stat `json:"stats"`
	// DetailStats is every figure the ride has data for, in a fixed order; nil on the dashboard story.
	DetailStats []Stat `json:"detail_stats,omitempty"`
	// Gauge is intensity on a ride, training level on the dashboard; nil when there is nothing to show.
	Gauge      *Gauge      `json:"gauge,omitempty"`
	Statements []Statement `json:"statements"`
	// Zones is nil on the dashboard and without a threshold heart rate.
	Zones *ZoneDistribution `json:"zones,omitempty"`
	// Indoor: a trainer ride has no route or speed, so the page shows no map and leads with time and load.
	Indoor bool `json:"indoor,omitempty"`
}

// Stat is one headline figure: "42,3" + "km" + "Distanz".
type Stat struct {
	Value string `json:"value"`
	Unit  string `json:"unit"`
	Label string `json:"label"`
}

// Gauge.Percent is clamped for the bar; Label keeps the real reading, since riders want to see above 100.
type Gauge struct {
	Percent int    `json:"percent"`
	Label   string `json:"label"`
	Caption string `json:"caption"`
}

// Statement.Kind lets the frontend label it and offer the way out of a hint_* without parsing German.
type Statement struct {
	Text   string `json:"text"`
	Metric string `json:"metric,omitempty"`
	// Metrics is empty when Metric is a multi-part narrative; the frontend then shows the Metric text.
	Metrics []Stat `json:"metrics,omitempty"`
	Kind    string `json:"kind"`
}

// RideFacts pointers are optional data: a nil field must never turn into a made-up statement.
type RideFacts struct {
	DistanceMeters *float64
	// Indoor is a trainer ride, see fitparse.Activity.Indoor.
	Indoor              bool
	ElapsedSeconds      int
	MovingSeconds       int
	ElevationGainMeters *float64
	IntensityFactor     *float64
	TSS                 *float64
	// LoadAssumed: TSS and IF came from the pulse on an assumed threshold, not one the rider entered.
	LoadAssumed bool
	// FromPower is false for a pulse estimate, which must say it is one.
	FromPower          bool
	HeadwindMps        *float64
	TemperatureCelsius *float64
	// PriorTSS are earlier rides' loads; below minRidesForComparison there is no "usual" to compare with.
	PriorTSS []float64
	// PriorSpeedsKmh are the only baseline for a rider with neither power meter nor heart-rate strap.
	PriorSpeedsKmh []float64
	// Course is nil without usable GPS; everything from it works without power or pulse.
	Course *CourseStats
	// StartedAt drives the subtitle, told in StartedAt's own zone; zero time means no subtitle.
	StartedAt time.Time
	// WeightKg turns climbing speed into W/kg; nil leaves that unsaid.
	WeightKg *float64
	// PrimaryMetric leads the headline figures; empty keeps the default order.
	PrimaryMetric string
	// Endurance is nil when the ride was too short, hard or ragged for decoupling to mean anything.
	Endurance *Efficiency
	// Zones is nil without a threshold heart rate or with too little pulse.
	Zones *ZoneDistribution
	// AvgHeartRate, BirthYear and Sex, with the weight, feed the calorie estimate; any missing means none.
	AvgHeartRate *float64
	BirthYear    *int
	Sex          *string
	// Milestones are the rider's bests before this ride; nil fields mean nothing to compare against.
	Milestones MilestoneFacts
}

// ageAtRide is the age in the ride's year, not today's.
func (f RideFacts) ageAtRide() (int, bool) {
	return ageAt(f.StartedAt, f.BirthYear)
}

// ageAt derives the age from the birth year, which unlike a stored age never goes stale.
func ageAt(t time.Time, birthYear *int) (int, bool) {
	if birthYear == nil || *birthYear <= 0 || t.IsZero() {
		return 0, false
	}
	age := t.Year() - *birthYear
	// A plausibility window catching typos like 1900 or a future year, not a judgement.
	if age < 10 || age > 100 {
		return 0, false
	}
	return age, true
}

// minRidesForComparison: with fewer earlier rides, "compared to your recent rides" is noise.
const minRidesForComparison = 3

// distanceMeters prefers the device's figure (wheel sensor, survives GPS dropouts) over the GPS track.
func (f RideFacts) distanceMeters() float64 {
	if f.DistanceMeters != nil && *f.DistanceMeters > 0 {
		return *f.DistanceMeters
	}
	if f.Course != nil {
		return f.Course.DistanceMeters
	}
	return 0
}

// avgSpeedKmh over moving time, not elapsed — coffee stops are not slow riding.
func (f RideFacts) avgSpeedKmh() float64 {
	seconds := f.MovingSeconds
	if seconds <= 0 {
		seconds = f.ElapsedSeconds
	}
	if seconds <= 0 {
		return 0
	}
	return f.distanceMeters() / float64(seconds) * 3.6
}

// metersPerKm separates flat from hilly independently of the ride's length.
func (f RideFacts) metersPerKm() float64 {
	km := f.distanceMeters() / 1000
	gain := f.climbingMeters()
	if km <= 0 || gain <= 0 {
		return 0
	}
	return gain / km
}

// climbingMeters is the device's elevation gain, else the GPS track's, else zero.
func (f RideFacts) climbingMeters() float64 {
	switch {
	case f.ElevationGainMeters != nil:
		return *f.ElevationGainMeters
	case f.Course != nil:
		return f.Course.ElevationGainMeters
	}
	return 0
}

// RideStory puts hints last: a rider wants to read what is known before what isn't.
func RideStory(f RideFacts) Story {
	story := Story{
		Title:       RideTitle(f),
		Subtitle:    germanDate(f.StartedAt),
		Stats:       headlineStats(f),
		DetailStats: detailStats(f),
		Gauge:       intensityGauge(f),
		Indoor:      f.Indoor,
	}
	if f.Zones != nil {
		story.Zones = f.Zones
	}

	var hints []Statement
	for _, s := range rideStatements(f) {
		if strings.HasPrefix(s.Kind, "hint_") {
			hints = append(hints, s)
			continue
		}
		story.Statements = append(story.Statements, s)
	}
	if f.LoadAssumed && f.TSS != nil {
		hints = append(hints, AssumedThresholdStatement("dieser Fahrt"))
	}

	story.Statements = append(story.Statements, hints...)
	return story
}

// rideStatements are everything the ride's facts support, in reading order, hints still mixed in.
func rideStatements(f RideFacts) []Statement {
	var out []Statement
	add := func(s Statement, ok bool) {
		if ok {
			out = append(out, s)
		}
	}

	add(effortStatement(f))
	add(loadStatement(f))
	add(paceStatement(f))
	add(climbStatement(f))
	// Without power, only the zone split catches an interval ride, whose drift would read as a verdict.
	if f.Endurance != nil && !f.isMixed() {
		out = append(out, efficiencyStatement(*f.Endurance))
	}
	if kcal, age, ok := f.calories(); ok {
		out = append(out, caloriesStatement(kcal, age))
	}
	if f.Zones != nil {
		out = append(out, f.Zones.Statements...)
	}
	out = append(out, contextStatements(f)...)
	add(comparisonStatement(f))
	out = append(out, milestoneStatements(f)...)
	return out
}

// effortBands name and explain a ride, easiest first; one list, so the title and effort card agree.
var effortBands = []struct{ session, text string }{
	{"Erholungsfahrt", "Das war locker — ein Tempo, das du sehr lange durchhalten könntest."},
	{"Grundlagenfahrt", "Ein gleichmäßiges, gut haltbares Tempo — die Intensität, in der Ausdauer aufgebaut wird."},
	{"zügige Tempofahrt", "Zügig unterwegs: anstrengend, aber noch weit vom Anschlag entfernt."},
	{"harte Einheit", "Hart: nahe an dem Tempo, das du gerade noch eine Stunde durchhalten kannst."},
	{"sehr harte Einheit", "Sehr hart — Wettkampf- oder Intervalltempo, das sich nicht lange durchhalten lässt."},
}

// powerEffortEdges are Coggan's IF bands: recovery, endurance, tempo, threshold, VO2max.
var powerEffortEdges = []float64{0.60, 0.75, 0.85, 0.95}

// effortBandFor reads pulse off the zone table: its scale is compressed, IF 0.88 is an easy hour.
func effortBandFor(intensityFactor float64, fromPower bool) int {
	if !fromPower {
		return zoneForRatio(intensityFactor)
	}
	band := 0
	for _, edge := range powerEffortEdges {
		if intensityFactor >= edge {
			band++
		}
	}
	return band
}

// isMixed: a real part above threshold, so the average band describes neither the hard nor the easy part.
func (f RideFacts) isMixed() bool {
	if f.Zones == nil {
		return false
	}
	_, _, hard := f.Zones.shares()
	return hard >= zoneMixedHardShare
}

func sessionKind(f RideFacts) string {
	if f.IntensityFactor == nil {
		return "Ausfahrt"
	}
	if f.isMixed() {
		return "Intervallfahrt"
	}
	return effortBands[effortBandFor(*f.IntensityFactor, f.FromPower)].session
}

// RideTitle ignores the GPS track: the ride list names rides without loading one, and a ride has one name everywhere.
func RideTitle(f RideFacts) string {
	f.Course = nil
	// Without an intensity, a ride that went nowhere is a trainer session, not an outing.
	if f.IntensityFactor == nil && f.Indoor {
		return "Trainer-Einheit"
	}
	kind := sessionKind(f)
	// Without an intensity the profile is still worth a word in the title.
	if f.IntensityFactor == nil && f.metersPerKm() >= 10 {
		kind = "hügelige Ausfahrt"
	}
	return strings.ToUpper(kind[:1]) + kind[1:]
}

var germanWeekdays = [...]string{"Sonntag", "Montag", "Dienstag", "Mittwoch", "Donnerstag", "Freitag", "Samstag"}

var germanMonths = [...]string{
	"Januar", "Februar", "März", "April", "Mai", "Juni",
	"Juli", "August", "September", "Oktober", "November", "Dezember",
}

// germanDate spells the date out by hand in t's own zone: Go has no locales, and a library for one line is absurd.
func germanDate(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return fmt.Sprintf("%s, %d. %s · %02d:%02d",
		germanWeekdays[int(t.Weekday())], t.Day(), germanMonths[int(t.Month())-1], t.Hour(), t.Minute())
}

// PrimaryMetric values are API contract; an unknown or empty one falls back to the default order.
const (
	MetricDistance  = "distance"
	MetricSpeed     = "speed"
	MetricDuration  = "duration"
	MetricElevation = "elevation"
	MetricLoad      = "load"
	// Never a PrimaryMetric choice: these only key detailStatsMap for the ride-detail grid.
	MetricHeartRate = "heart_rate"
	MetricIntensity = "intensity"
	MetricDrift     = "drift"
	MetricHeadwind  = "headwind"
)

// defaultMetricOrder leads with distance, the figure every rider quotes.
var defaultMetricOrder = []string{
	MetricDistance, MetricDuration, MetricElevation, MetricSpeed, MetricLoad,
}

// headlineStatsLimit: a fourth figure would wrap to its own row on a phone.
const headlineStatsLimit = 3

// headlineStats skips figures the ride lacks, so the next one moves up: a preference must not leave a gap.
func headlineStats(f RideFacts) []Stat {
	available := detailStatsMap(f)

	var stats []Stat
	seen := map[string]bool{}
	for _, metric := range append([]string{f.PrimaryMetric}, defaultMetricOrder...) {
		if metric == "" || seen[metric] {
			continue
		}
		seen[metric] = true
		if stat, ok := available[metric]; ok {
			stats = append(stats, stat)
		}
		if len(stats) == headlineStatsLimit {
			break
		}
	}
	return stats
}

// detailStatsMap holds every figure the ride has data for, keyed by metric; missing ones are absent.
func detailStatsMap(f RideFacts) map[string]Stat {
	available := map[string]Stat{}
	for metric, stat := range detailStatFuncs {
		if s, ok := stat(f); ok {
			available[metric] = s
		}
	}
	return available
}

// detailStatFuncs compute each figure, or report that the ride has no data for it.
var detailStatFuncs = map[string]func(RideFacts) (Stat, bool){
	MetricDistance:  detailDistanceStat,
	MetricDuration:  detailDurationStat,
	MetricElevation: detailElevationStat,
	MetricSpeed:     detailSpeedStat,
	MetricLoad:      detailLoadStat,
	MetricHeartRate: detailHeartRateStat,
	MetricIntensity: detailIntensityStat,
	MetricDrift:     detailDriftStat,
	MetricHeadwind:  detailHeadwindStat,
}

func detailDistanceStat(f RideFacts) (Stat, bool) {
	km := f.distanceMeters() / 1000
	return Stat{Value: decimal(km, 1), Unit: "km", Label: "Distanz"}, km > 0
}

func detailDurationStat(f RideFacts) (Stat, bool) {
	if f.ElapsedSeconds <= 0 {
		return Stat{}, false
	}
	value, unit := durationParts(f.ElapsedSeconds)
	return Stat{Value: value, Unit: unit, Label: "Dauer"}, true
}

func detailElevationStat(f RideFacts) (Stat, bool) {
	gain := f.climbingMeters()
	return Stat{Value: fmt.Sprintf("%d", int(gain+0.5)), Unit: "hm", Label: "Anstieg"}, gain >= 50
}

func detailSpeedStat(f RideFacts) (Stat, bool) {
	speed := f.avgSpeedKmh()
	return Stat{Value: decimal(speed, 1), Unit: "km/h", Label: "⌀ Tempo"}, speed > 0
}

func detailLoadStat(f RideFacts) (Stat, bool) {
	if f.TSS == nil {
		return Stat{}, false
	}
	label := "Belastung"
	if f.LoadAssumed {
		label = "Belastung (geschätzt)"
	}
	return Stat{Value: fmt.Sprintf("%d", int(*f.TSS+0.5)), Label: label}, true
}

func detailHeartRateStat(f RideFacts) (Stat, bool) {
	recorded := f.AvgHeartRate != nil && *f.AvgHeartRate > 0
	if !recorded {
		return Stat{}, false
	}
	return Stat{Value: fmt.Sprintf("%d", int(*f.AvgHeartRate+0.5)), Unit: "bpm", Label: "⌀ Puls"}, true
}

func detailIntensityStat(f RideFacts) (Stat, bool) {
	if f.IntensityFactor == nil {
		return Stat{}, false
	}
	return Stat{Value: decimal(*f.IntensityFactor, 2), Label: "Intensität (IF)"}, true
}

// detailDriftStat uses rideStatements' guard: decoupling only means something on a steady ride.
func detailDriftStat(f RideFacts) (Stat, bool) {
	if f.Endurance == nil || f.isMixed() {
		return Stat{}, false
	}
	return Stat{Value: decimal(absf(f.Endurance.DecouplingPct), 1), Unit: "%", Label: "Abfall 2. Hälfte"}, true
}

func detailHeadwindStat(f RideFacts) (Stat, bool) {
	// Unknown wind is not 0 % headwind: without a measurement there is no figure.
	if f.Course == nil || !f.Course.HasWind {
		return Stat{}, false
	}
	return Stat{
		Value: fmt.Sprintf("%d", int(f.Course.HeadwindShare*100+0.5)), Unit: "%", Label: "Gegenwind",
	}, true
}

// detailStats orders detailStatsMap for the ride-detail grid.
func detailStats(f RideFacts) []Stat {
	available := detailStatsMap(f)
	order := []string{
		MetricDistance, MetricDuration, MetricSpeed, MetricHeartRate, MetricLoad,
		MetricElevation, MetricDrift, MetricIntensity, MetricHeadwind,
	}
	stats := make([]Stat, 0, len(order))
	for _, metric := range order {
		if stat, ok := available[metric]; ok {
			stats = append(stats, stat)
		}
	}
	return stats
}

// intensityGauge: 100 % is the effort held for an hour, so harder rides go above it and the bar clamps.
func intensityGauge(f RideFacts) *Gauge {
	if f.IntensityFactor == nil {
		return nil
	}
	percent := int(*f.IntensityFactor*100 + 0.5)
	caption := "aus deiner Leistung"
	label := fmt.Sprintf("%d %% Intensität", percent)
	if !f.FromPower {
		caption = "aus deinem Puls geschätzt"
		// On pulse, 88 % is an easy ride, not nearly flat out as on power, so the label names the scale.
		label = fmt.Sprintf("%d %% deines Schwellenpulses", percent)
	}
	return &Gauge{
		Percent: min(percent, 100),
		Label:   label,
		Caption: caption,
	}
}

func effortStatement(f RideFacts) (Statement, bool) {
	if f.IntensityFactor == nil {
		return Statement{
			Text: "Wie anstrengend diese Fahrt für dich war, kann die App noch nicht einordnen — " +
				"dafür fehlt dein FTP-Wert (Leistung) oder deine Schwellen-Herzfrequenz im Profil.",
			Kind: "hint_profile",
		}, true
	}

	text := effortBands[effortBandFor(*f.IntensityFactor, f.FromPower)].text
	if f.isMixed() {
		// An interval ride was anything but steady; the zone card below carries the split.
		text = "Wechselhaft: ein Teil der Fahrt lag klar über deiner Schwelle, der Rest deutlich " +
			"darunter. Der Schnitt liegt dazwischen und beschreibt keins von beidem."
	}

	source := "aus deiner Leistung"
	if !f.FromPower {
		source = "aus deinem Puls geschätzt"
	}
	return Statement{
		Text:    text,
		Metric:  fmt.Sprintf("Intensität (IF) %s · %s", decimal(*f.IntensityFactor, 2), source),
		Metrics: []Stat{{Value: decimal(*f.IntensityFactor, 2), Label: "Intensität (IF)"}},
		Kind:    "effort",
	}, true
}

// loadStatement uses the usual single-ride TSS bands: under 50 low, 100 medium, 200 high, then very high.
func loadStatement(f RideFacts) (Statement, bool) {
	if f.TSS == nil {
		return Statement{}, false
	}

	var text string
	switch t := *f.TSS; {
	case t < 50:
		text = "Als Trainingsreiz war das klein — morgen bist du wieder frisch."
	case t < 100:
		text = "Ein solider Trainingsreiz, den du über Nacht wegsteckst."
	case t < 200:
		text = "Ordentliche Belastung — morgen wirst du sie in den Beinen spüren."
	case t < 300:
		text = "Große Belastung: plane ein bis zwei ruhige Tage danach ein."
	default:
		text = "Sehr große Belastung — so etwas braucht mehrere Tage Erholung."
	}
	label := "Belastung (TSS)"
	if f.LoadAssumed {
		label = "Belastung (geschätzt)"
	}
	return Statement{
		Text:    text,
		Metric:  fmt.Sprintf("%s %d", label, int(*f.TSS+0.5)),
		Metrics: []Stat{{Value: fmt.Sprintf("%d", int(*f.TSS+0.5)), Label: label}},
		Kind:    "load",
	}, true
}

// paceStatement is the only effort reading without sensors, so it says itself that speed is no verdict.
func paceStatement(f RideFacts) (Statement, bool) {
	speed := f.avgSpeedKmh()
	if speed <= 0 {
		return Statement{}, false
	}
	metersPerKm := f.metersPerKm()

	text := fmt.Sprintf("Du bist im Schnitt %s km/h gefahren.", decimal(speed, 1))
	if metersPerKm >= 8 {
		text = fmt.Sprintf(
			"Du bist im Schnitt %s km/h gefahren — und das auf einer Strecke mit %d Höhenmetern pro Kilometer, "+
				"wo dasselbe Tempo mehr Arbeit ist als in der Ebene.",
			decimal(speed, 1), int(metersPerKm+0.5))
	}

	text += paceComparedToRecentRides(speed, f.PriorSpeedsKmh)

	if f.IntensityFactor == nil {
		text += " Wie anstrengend das für dich war, sagt das Tempo allerdings nicht: " +
			"Wind, Steigung, Untergrund und Rad zählen genauso mit."
	}

	metric := fmt.Sprintf("⌀ %s km/h · %s km", decimal(speed, 1), decimal(f.distanceMeters()/1000, 1))
	metrics := []Stat{
		{Value: decimal(speed, 1), Unit: "km/h", Label: "⌀ Tempo"},
		{Value: decimal(f.distanceMeters()/1000, 1), Unit: "km", Label: "Distanz"},
	}
	return Statement{Text: text, Metric: metric, Metrics: metrics, Kind: "pace"}, true
}

// paceComparedToRecentRides places speed against the median of earlier rides, if there are enough.
func paceComparedToRecentRides(speed float64, priorSpeedsKmh []float64) string {
	if len(priorSpeedsKmh) < minRidesForComparison {
		return ""
	}
	if median := medianOf(priorSpeedsKmh); median > 0 {
		switch ratio := speed / median; {
		case ratio >= 1.08:
			return " Das ist schneller als auf deinen letzten Fahrten."
		case ratio <= 0.92:
			return " Das ist langsamer als auf deinen letzten Fahrten."
		}
	}
	return ""
}

// climbStatement's W/kg is Ferrari's rough conversion, and the text says so: measured it is not.
func climbStatement(f RideFacts) (Statement, bool) {
	if f.Course == nil || f.Course.BestClimb == nil {
		return Statement{}, false
	}
	c := *f.Course.BestClimb

	text := fmt.Sprintf(
		"Dein längster Anstieg ging über %s km bei %s %% Steigung. Du bist ihn mit %d Höhenmetern "+
			"pro Stunde hochgefahren — diese Kletterrate kannst du direkt mit anderen Fahrten "+
			"vergleichen, ganz ohne Messgeräte am Rad.",
		decimal(c.DistanceMeters/1000, 1), decimal(c.GradePct, 1), int(c.VAM+0.5))

	metric := fmt.Sprintf("%d hm/h · %d Höhenmeter · %s", int(c.VAM+0.5), int(c.GainMeters+0.5), duration(int(c.Seconds)))
	// Tiles too, so a rider can scan the climb instead of re-reading the sentence.
	climbValue, climbUnit := durationParts(int(c.Seconds))
	metrics := []Stat{
		{Value: decimal(c.DistanceMeters/1000, 1), Unit: "km", Label: "Distanz"},
		{Value: decimal(c.GradePct, 1), Unit: "%", Label: "Steigung"},
		{Value: climbValue, Unit: climbUnit, Label: "Dauer"},
		{Value: fmt.Sprintf("%d", int(c.VAM+0.5)), Unit: "hm/h", Label: "Kletterrate"},
		{Value: fmt.Sprintf("%d", int(c.GainMeters+0.5)), Unit: "hm", Label: "Höhenmeter"},
	}

	if wkg, ok := c.RelativePowerWkg(); ok && f.WeightKg != nil && *f.WeightKg > 0 {
		text += fmt.Sprintf(
			" Bei deinem Gewicht entspricht das grob %s Watt pro Kilogramm, also rund %d Watt — "+
				"überschlagen aus Steigung und Tempo, nicht gemessen.",
			decimal(wkg, 1), int(wkg**f.WeightKg+0.5))
		metric += fmt.Sprintf(" · ≈ %s W/kg", decimal(wkg, 1))
		metrics = append(metrics, Stat{Value: decimal(wkg, 1), Unit: "W/kg"})
	}

	return Statement{Text: text, Metric: metric, Metrics: metrics, Kind: "climb"}, true
}

// contextStatements mention only clearly noticeable conditions: 0.2 m/s of wind would be noise.
func contextStatements(f RideFacts) []Statement {
	var out []Statement
	for _, context := range []func(RideFacts) (Statement, bool){
		windContextStatement, terrainContextStatement, temperatureContextStatement,
	} {
		if s, ok := context(f); ok {
			out = append(out, s)
		}
	}
	return out
}

func windContextStatement(f RideFacts) (Statement, bool) {
	// Per-heading wind beats the hourly average, which cancels itself out on an out-and-back (see Course).
	if c := f.Course; c != nil && c.HasWind {
		return windShareStatement(*c), true
	}
	noticeable := f.HeadwindMps != nil && absf(*f.HeadwindMps) >= 1.0
	if !noticeable {
		return Statement{}, false
	}
	wind := *f.HeadwindMps
	text := "Im Schnitt hattest du Gegenwind — der kostet Tempo bei gleicher Anstrengung, " +
		"deine Geschwindigkeit sagt an so einem Tag weniger über deine Form aus."
	if wind < 0 {
		text = "Im Schnitt hattest du Rückenwind — dadurch fielen die Zeiten leichter als die Anstrengung vermuten lässt."
	}
	return Statement{
		Text:    text,
		Metric:  fmt.Sprintf("⌀ %s m/s %s", decimal(absf(wind), 1), windLabel(wind)),
		Metrics: []Stat{{Value: decimal(absf(wind), 1), Unit: "m/s", Label: windLabel(wind)}},
		Kind:    "context",
	}, true
}

func terrainContextStatement(f RideFacts) (Statement, bool) {
	if c := f.Course; c != nil && c.HasTerrain && (c.ClimbDistanceShare >= 0.15 || f.metersPerKm() >= 8) {
		return terrainStatement(*c, f.metersPerKm()), true
	}
	hilly := f.ElevationGainMeters != nil && *f.ElevationGainMeters >= 300
	if !hilly {
		return Statement{}, false
	}
	gain := *f.ElevationGainMeters
	return Statement{
		Text: "Die Strecke war hügelig. Bergauf steigt die Anstrengung stark an, " +
			"auch wenn die Durchschnittsgeschwindigkeit dadurch niedriger aussieht.",
		Metric:  fmt.Sprintf("%d Höhenmeter", int(gain+0.5)),
		Metrics: []Stat{{Value: fmt.Sprintf("%d", int(gain+0.5)), Unit: "hm", Label: "Anstieg"}},
		Kind:    "context",
	}, true
}

func temperatureContextStatement(f RideFacts) (Statement, bool) {
	t := f.TemperatureCelsius
	noticeable := t != nil && (*t >= 27 || *t <= 5)
	if !noticeable {
		return Statement{}, false
	}
	text := "Es war heiß. Bei Hitze arbeitet der Kreislauf zusätzlich gegen die Wärme — " +
		"der Puls liegt höher als sonst bei gleichem Tempo."
	if *t <= 5 {
		text = "Es war kalt. In der Kälte kommt der Kreislauf langsamer in Gang, " +
			"der Puls bleibt am Anfang oft niedriger als die Anstrengung."
	}
	return Statement{
		Text:    text,
		Metric:  fmt.Sprintf("⌀ %d °C", int(*t+0.5)),
		Metrics: []Stat{{Value: fmt.Sprintf("%d", int(*t+0.5)), Unit: "°C", Label: "Temperatur"}},
		Kind:    "context",
	}, true
}

func comparisonStatement(f RideFacts) (Statement, bool) {
	if f.TSS == nil {
		return Statement{}, false
	}
	if len(f.PriorTSS) < minRidesForComparison {
		return Statement{
			Text: fmt.Sprintf(
				"Für einen Vergleich mit deinen sonstigen Fahrten sind es noch zu wenige (%d bisher). "+
					"Ab ein paar Fahrten mehr kann die App einordnen, ob eine Einheit für dich hart oder normal war.",
				len(f.PriorTSS)),
			Kind: "hint_history",
		}, true
	}

	median := medianOf(f.PriorTSS)
	if median <= 0 {
		return Statement{}, false
	}

	ratio := *f.TSS / median
	var text string
	switch {
	case ratio >= 1.3:
		text = "Deutlich anstrengender als deine üblichen Fahrten."
	case ratio <= 0.7:
		text = "Ruhiger als deine üblichen Fahrten."
	default:
		text = "Das liegt im Rahmen deiner üblichen Fahrten."
	}
	return Statement{
		Text:    text,
		Metric:  fmt.Sprintf("Belastung sonst im Mittel %d", int(median+0.5)),
		Metrics: []Stat{{Value: fmt.Sprintf("%d", int(median+0.5)), Label: "Sonst im Mittel"}},
		Kind:    "comparison",
	}, true
}

// windShareStatement reports the distance ridden into the wind: an out-and-back's mean headwind is ~0.
func windShareStatement(c CourseStats) Statement {
	head, tail := int(c.HeadwindShare*100+0.5), int(c.TailwindShare*100+0.5)

	var text string
	switch {
	case head >= 40 && c.HeadwindOnClimbShare >= 0.5 && c.ClimbDistanceShare > 0:
		text = fmt.Sprintf(
			"Auf %d %% der Strecke ging es gegen den Wind — und der Gegenwind lag überwiegend in den Anstiegen. "+
				"Diese Kombination ist die härteste, die eine Runde zu bieten hat.", head)
	case head >= 40:
		text = fmt.Sprintf(
			"Auf %d %% der Strecke ging es gegen den Wind, auf %d %% mit ihm. "+
				"Gegenwind kostet Tempo bei gleicher Anstrengung — deine Geschwindigkeit sagt an so einem Tag "+
				"weniger über deine Form aus.", head, tail)
	case tail >= 40:
		text = fmt.Sprintf(
			"Der Wind war überwiegend auf deiner Seite: %d %% der Strecke mit Rückenwind, nur %d %% dagegen. "+
				"Die Zeiten fielen dadurch leichter als die Anstrengung vermuten lässt.", tail, head)
	default:
		text = "Der Wind kam meist von der Seite — der bremst kaum, macht aber die Lenkung unruhig."
	}

	return Statement{
		Text: text,
		Metric: fmt.Sprintf("⌀ %s m/s Wind aus %s · %d %% gegen, %d %% mit",
			decimal(c.MeanWindSpeedMps, 1), compassName(c.WindFromDeg), head, tail),
		Metrics: []Stat{
			{Value: decimal(c.MeanWindSpeedMps, 1), Unit: "m/s", Label: "⌀ Wind aus " + compassName(c.WindFromDeg)},
			{Value: fmt.Sprintf("%d", head), Unit: "%", Label: "Gegenwind"},
			{Value: fmt.Sprintf("%d", tail), Unit: "%", Label: "Rückenwind"},
		},
		Kind: "context",
	}
}

func terrainStatement(c CourseStats, metersPerKm float64) Statement {
	share := int(c.ClimbDistanceShare*100 + 0.5)

	text := fmt.Sprintf(
		"Auf etwa %d %% der Strecke ging es aufwärts. Bergauf steigt die Anstrengung stark an, "+
			"auch wenn die Durchschnittsgeschwindigkeit dadurch niedriger aussieht.", share)
	if c.SteepestGradePct >= 6 {
		text += fmt.Sprintf(" Die steilste längere Rampe hatte rund %s %% Steigung.",
			decimal(c.SteepestGradePct, 1))
	}

	return Statement{
		Text: text,
		Metric: fmt.Sprintf("%d Höhenmeter · %d hm pro km",
			int(c.ElevationGainMeters+0.5), int(metersPerKm+0.5)),
		Metrics: []Stat{
			{Value: fmt.Sprintf("%d", int(c.ElevationGainMeters+0.5)), Unit: "hm", Label: "Anstieg"},
			{Value: fmt.Sprintf("%d", int(metersPerKm+0.5)), Unit: "hm/km"},
		},
		Kind: "context",
	}
}

func windLabel(headwindMps float64) string {
	if headwindMps < 0 {
		return "Rückenwind"
	}
	return "Gegenwind"
}

// medianOf is 0 for no values, which every caller reads as "make no claim".
func medianOf(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	mid := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[mid]
	}
	return (sorted[mid-1] + sorted[mid]) / 2
}

func absf(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// decimal uses the German decimal comma: these strings go straight into the UI.
func decimal(v float64, digits int) string {
	return strings.Replace(fmt.Sprintf("%.*f", digits, v), ".", ",", 1)
}

func duration(seconds int) string {
	value, unit := durationParts(seconds)
	return value + " " + unit
}

// durationParts splits number and unit so the number can be typeset large.
func durationParts(seconds int) (value, unit string) {
	h, m := seconds/3600, (seconds%3600)/60
	if h > 0 {
		return fmt.Sprintf("%d:%02d", h, m), "h"
	}
	return fmt.Sprintf("%d", m), "min"
}

func durationStat(seconds int, label string) Stat {
	value, unit := durationParts(seconds)
	return Stat{Value: value, Unit: unit, Label: label}
}

// AssumedThresholdStatement is neutral, not a warning: the assumed load is still the best figure there is.
func AssumedThresholdStatement(whose string) Statement {
	return Statement{
		Text: "Die Belastung " + whose + " ist aus deinem Puls geschätzt, mit einer angenommenen " +
			"Schwellen-Herzfrequenz: 92 % deines höchsten gemessenen Pulses. Trag deine eigene " +
			"Schwelle im Profil ein, dann werden Belastung, Fitness und Zonen genauer.",
		Metric: "Schwelle angenommen, nicht eingetragen",
		Kind:   "estimate",
	}
}
