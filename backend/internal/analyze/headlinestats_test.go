package analyze

import (
	"strings"
	"testing"
)

func statLabels(stats []Stat) []string {
	out := make([]string, len(stats))
	for i, s := range stats {
		out[i] = s.Label
	}
	return out
}

func fullRide() RideFacts {
	return RideFacts{
		DistanceMeters:      f64(42300),
		ElevationGainMeters: f64(620),
		TSS:                 f64(101),
		ElapsedSeconds:      5400,
		MovingSeconds:       5300,
	}
}

func TestHeadlineStatsDefaultToDistanceDurationClimbing(t *testing.T) {
	got := statLabels(headlineStats(fullRide()))
	want := []string{"Distanz", "Dauer", "Anstieg"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("default order %v, want %v", got, want)
	}
}

func TestHeadlineStatsHonoursPreference(t *testing.T) {
	for _, tc := range []struct{ metric, wantFirst string }{
		{MetricSpeed, "⌀ Tempo"},
		{MetricDuration, "Dauer"},
		{MetricElevation, "Anstieg"},
		{MetricLoad, "Belastung"},
		{MetricDistance, "Distanz"},
	} {
		f := fullRide()
		f.PrimaryMetric = tc.metric
		got := statLabels(headlineStats(f))
		if len(got) == 0 || got[0] != tc.wantFirst {
			t.Errorf("preference %q: got %v, want %q first", tc.metric, got, tc.wantFirst)
		}
		if len(got) != headlineStatsLimit {
			t.Errorf("preference %q: %d figures, want %d", tc.metric, len(got), headlineStatsLimit)
		}
	}
}

// A preference never leaves an empty slot: without climbing, the next available figure moves up.
func TestHeadlineStatsSkipsMissingPreferredMetric(t *testing.T) {
	f := RideFacts{
		DistanceMeters: f64(20000),
		ElapsedSeconds: 3600,
		MovingSeconds:  3600,
		PrimaryMetric:  MetricElevation,
	}
	got := statLabels(headlineStats(f))
	if len(got) == 0 {
		t.Fatal("no figures at all")
	}
	if got[0] == "Anstieg" {
		t.Error("climbing shown for a ride that recorded none")
	}
	if got[0] != "Distanz" {
		t.Errorf("got %v, want the default order to take over", got)
	}
}

func TestHeadlineStatsNoDuplicateWhenPreferenceIsAlreadyFirst(t *testing.T) {
	f := fullRide()
	f.PrimaryMetric = MetricDistance
	got := statLabels(headlineStats(f))

	seen := map[string]bool{}
	for _, label := range got {
		if seen[label] {
			t.Errorf("figure %q listed twice: %v", label, got)
		}
		seen[label] = true
	}
}

func TestHeadlineStatsIgnoresUnknownPreference(t *testing.T) {
	f := fullRide()
	f.PrimaryMetric = "wattstunden-pro-mondphase"
	got := statLabels(headlineStats(f))
	if len(got) == 0 || got[0] != "Distanz" {
		t.Errorf("unknown preference should fall back to the default order, got %v", got)
	}
}

// Unlike headlineStats' curated few, the detail grid shows every figure the ride has, in a fixed order.
func TestDetailStatsShowEveryAvailableFigureInAFixedOrder(t *testing.T) {
	f := fullRide()
	f.AvgHeartRate = f64(142)
	f.IntensityFactor = f64(0.74)
	f.Course = &CourseStats{DistanceMeters: 42300, HeadwindShare: 0.41, HasWind: true}
	got := statLabels(detailStats(f))
	want := []string{"Distanz", "Dauer", "⌀ Tempo", "⌀ Puls", "Belastung", "Anstieg", "Intensität (IF)", "Gegenwind"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("detailStats order %v, want %v", got, want)
	}
}

func TestDetailStatsLeaveOutAWindNobodyMeasured(t *testing.T) {
	f := fullRide()
	f.Course = &CourseStats{DistanceMeters: 42300}
	if got := strings.Join(statLabels(detailStats(f)), ","); strings.Contains(got, "Gegenwind") {
		t.Errorf("a ride without wind data shows a headwind figure: %s", got)
	}
}

func TestDetailStatsOmitsWhatIsUnavailable(t *testing.T) {
	f := RideFacts{DistanceMeters: f64(20000), ElapsedSeconds: 3600, MovingSeconds: 3600}
	got := detailStats(f)
	for _, s := range got {
		if s.Label == "⌀ Puls" || s.Label == "Intensität (IF)" || s.Label == "Gegenwind" || s.Label == "Abfall 2. Hälfte" {
			t.Errorf("detailStats included %q with no source data for it", s.Label)
		}
	}
}

// A trainer ride has no distance or speed, so its tiles lead with time; without intensity its title names it.
func TestTrainerRideTilesLeadWithTimeAndMarkAnAssumedLoad(t *testing.T) {
	f := RideFacts{Indoor: true, ElapsedSeconds: 3600, MovingSeconds: 3600, AvgHeartRate: f64(138)}
	if got := strings.Join(statLabels(detailStats(f)), ","); got != "Dauer,⌀ Puls" {
		t.Errorf("trainer ride tiles %q, want Dauer,⌀ Puls", got)
	}
	if got := RideTitle(f); got != "Trainer-Einheit" {
		t.Errorf("trainer ride title %q, want Trainer-Einheit", got)
	}
	f.TSS, f.IntensityFactor, f.LoadAssumed = f64(55), f64(0.74), true
	got := detailStats(f)
	if labels := strings.Join(statLabels(got), ","); labels != "Dauer,⌀ Puls,Belastung (geschätzt),Intensität (IF)" {
		t.Errorf("trainer ride with assumed load %q", labels)
	}
	story := RideStory(f)
	var estimate bool
	for _, s := range story.Statements {
		estimate = estimate || s.Kind == "estimate"
	}
	if !story.Indoor || !estimate {
		t.Errorf("story indoor %v, estimate statement %v; want both", story.Indoor, estimate)
	}
}
