package analyze

import (
	"strings"
	"testing"
	"time"
)

// weeks is n consecutive weeks of three rides each; km and speedKmh per index shape a trend.
func weeks(n int, km func(i int) float64, speedKmh func(i int) float64) []Week {
	out := make([]Week, n)
	start := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	for i := range out {
		distance := km(i) * 1000
		seconds := int(distance / (speedKmh(i) / 3.6))
		out[i] = Week{
			Start:          start.AddDate(0, 0, 7*i),
			Rides:          3,
			DistanceMeters: distance,
			MovingSeconds:  seconds,
			AvgSpeedKmh:    f64(speedKmh(i)),
		}
	}
	return out
}

func statementText(statements []Statement) string {
	var b strings.Builder
	for _, s := range statements {
		b.WriteString(s.Text + " " + s.Metric + " ")
	}
	return b.String()
}

func TestProgressReportsGettingFaster(t *testing.T) {
	// Four weeks at 26 km/h, then four at 28.
	got := progressStatements(weeks(8, func(int) float64 { return 100 }, func(i int) float64 {
		if i < 4 {
			return 26
		}
		return 28
	}))

	text := statementText(got)
	if !strings.Contains(text, "schneller") {
		t.Errorf("2 km/h faster over two months not reported: %q", text)
	}
	// Honesty caveat is part of the statement, not a footnote elsewhere.
	if !strings.Contains(text, "Wind") {
		t.Errorf("speed claim made without naming its limits: %q", text)
	}
}

func TestProgressReportsSlowingDown(t *testing.T) {
	got := progressStatements(weeks(8, func(int) float64 { return 100 }, func(i int) float64 {
		if i < 4 {
			return 29
		}
		return 26
	}))
	if !strings.Contains(statementText(got), "unter dem von vor zwei Monaten") {
		t.Errorf("slowing down not reported: %q", statementText(got))
	}
}

// Half a km/h across two months is noise, not progress.
func TestProgressIgnoresTinySpeedChanges(t *testing.T) {
	got := progressStatements(weeks(8, func(int) float64 { return 100 }, func(i int) float64 {
		if i < 4 {
			return 26
		}
		return 26.2
	}))
	if !strings.Contains(statementText(got), "gleich geblieben") {
		t.Errorf("0.2 km/h sold as a change: %q", statementText(got))
	}
}

func TestProgressReportsVolume(t *testing.T) {
	more := progressStatements(weeks(8, func(i int) float64 {
		if i < 4 {
			return 80
		}
		return 120
	}, func(int) float64 { return 26 }))
	if !strings.Contains(statementText(more), "mehr Kilometer") {
		t.Errorf("rising volume not reported: %q", statementText(more))
	}

	less := progressStatements(weeks(8, func(i int) float64 {
		if i < 4 {
			return 120
		}
		return 70
	}, func(int) float64 { return 26 }))
	if !strings.Contains(statementText(less), "weniger unterwegs") {
		t.Errorf("falling volume not reported: %q", statementText(less))
	}
}

// Without two comparable blocks, saying so beats inventing a direction.
func TestProgressNeedsTwoBlocks(t *testing.T) {
	got := progressStatements(weeks(5, func(int) float64 { return 100 }, func(int) float64 { return 26 }))
	if len(got) != 1 || got[0].Kind != "hint_history" {
		t.Fatalf("trend claimed from 5 weeks: %+v", got)
	}
	if !strings.Contains(got[0].Text, "8 Wochen") {
		t.Errorf("the note should say how many weeks are needed, got %q", got[0].Text)
	}
}

func TestBlockSpeedIsDistanceOverTime(t *testing.T) {
	block := []Week{
		{DistanceMeters: 10_000, MovingSeconds: 1800},   // 20 km/h
		{DistanceMeters: 100_000, MovingSeconds: 12000}, // 30 km/h
	}
	got := blockSpeed(block)
	// 110 km in 13800 s is 28.7 km/h; the mean of the weekly averages, 25, would weigh the spin like the tour.
	if got < 28.5 || got > 28.9 {
		t.Errorf("blockSpeed = %.2f km/h, want ~28.7 (total distance over total time)", got)
	}
}

// A streak counts back from the latest week with a ride; more than 7 days between entries ends it.
func TestCurrentStreakCountsTheUnbrokenWeeksUpToTheLatest(t *testing.T) {
	t.Run("no weeks at all", func(t *testing.T) {
		if got := currentStreakWeeks(nil, time.Now()); got != 0 {
			t.Errorf("currentStreakWeeks(nil) = %d, want 0", got)
		}
	})

	t.Run("unbroken run counts every week", func(t *testing.T) {
		w := weeks(5, func(int) float64 { return 50 }, func(int) float64 { return 25 })
		now := w[len(w)-1].Start // "today" falls in the most recent week
		if got := currentStreakWeeks(w, now); got != 5 {
			t.Errorf("currentStreakWeeks = %d, want 5", got)
		}
	})

	t.Run("a gap ends the streak before it", func(t *testing.T) {
		start := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
		w := []Week{
			{Start: start},                    // isolated week, 3 weeks before the gap
			{Start: start.AddDate(0, 0, 7*4)}, // week 4: streak starts here
			{Start: start.AddDate(0, 0, 7*5)}, // week 5
			{Start: start.AddDate(0, 0, 7*6)}, // week 6: most recent
		}
		now := start.AddDate(0, 0, 7*6)
		if got := currentStreakWeeks(w, now); got != 3 {
			t.Errorf("currentStreakWeeks = %d, want 3 (only the last unbroken run)", got)
		}
	})
}

// The calendar ends a streak too, or a rider who stopped weeks ago keeps their old streak forever.
func TestCurrentStreakEndsOnceAWholeWeekPassesWithoutARide(t *testing.T) {
	w := weeks(5, func(int) float64 { return 50 }, func(int) float64 { return 25 })
	lastActive := w[len(w)-1].Start
	t.Run("still within the grace week", func(t *testing.T) {
		now := lastActive.AddDate(0, 0, 7) // one week later, same as the grace boundary
		if got := currentStreakWeeks(w, now); got != 5 {
			t.Errorf("currentStreakWeeks = %d, want 5 (streak survives the week right after)", got)
		}
	})
	t.Run("a full week with nothing logged ends it", func(t *testing.T) {
		// Days +7 to +13 are the grace week; the streak breaks only once now reaches the week after it.
		now := lastActive.AddDate(0, 0, 14)
		if got := currentStreakWeeks(w, now); got != 0 {
			t.Errorf("currentStreakWeeks = %d, want 0 (a whole week has passed with no ride)", got)
		}
	})
	t.Run("two months later it's definitely over", func(t *testing.T) {
		now := lastActive.AddDate(0, 0, 56)
		if got := currentStreakWeeks(w, now); got != 0 {
			t.Errorf("currentStreakWeeks = %d, want 0 (long gone stale)", got)
		}
	})
}

func TestMondayOfWeekTruncatesToTheISOWeekStart(t *testing.T) {
	// A Thursday should truncate back to the Monday of the same ISO week.
	thursday := time.Date(2026, 1, 8, 15, 30, 0, 0, time.UTC)
	want := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	if got := mondayOfWeek(thursday); !got.Equal(want) {
		t.Errorf("mondayOfWeek(%v) = %v, want %v", thursday, got, want)
	}
	// Sunday belongs to the week begun the Monday before; Go's Weekday() calls Sunday 0, the off-by-one to avoid.
	sunday := time.Date(2026, 1, 11, 8, 0, 0, 0, time.UTC)
	if got := mondayOfWeek(sunday); !got.Equal(want) {
		t.Errorf("mondayOfWeek(%v) = %v, want %v", sunday, got, want)
	}
	// Already a Monday at midnight: identity.
	if got := mondayOfWeek(want); !got.Equal(want) {
		t.Errorf("mondayOfWeek(%v) = %v, want %v (identity)", want, got, want)
	}
}

// Trainer time covers no km: speed counts the time outside only, and a block with none outside has no speed.
func TestBlockSpeedCountsOnlyTheTimeOutside(t *testing.T) {
	block := []Week{
		{DistanceMeters: 30_000, MovingSeconds: 3600 + 3600, IndoorMovingSeconds: 3600}, // 30 km/h outside
	}
	if got := blockSpeed(block); got < 29.9 || got > 30.1 {
		t.Errorf("blockSpeed = %.2f, want 30 (the trainer hour left out)", got)
	}
	if got := blockSpeed([]Week{{MovingSeconds: 3600, IndoorMovingSeconds: 3600}}); got != 0 {
		t.Errorf("trainer-only block speed = %.2f, want 0 (no speed)", got)
	}
}

// A trainer winter has more hours than autumn, almost no km: compared by time, nothing says slower or less.
func TestTrainerWinterIsComparedByTimeNotKm(t *testing.T) {
	w := weeks(8, func(int) float64 { return 80 }, func(int) float64 { return 25 })
	for i := 4; i < 8; i++ {
		// Four hours a week, all indoors, one short ride outside in total.
		w[i].DistanceMeters, w[i].MovingSeconds, w[i].IndoorMovingSeconds, w[i].AvgSpeedKmh = 0, 4*3600, 4*3600, nil
	}
	w[7].DistanceMeters, w[7].MovingSeconds = 15_000, 4*3600+1800 // 30 min outside at 30 km/h
	text := statementText(progressStatements(w))
	for _, want := range []string{"vor allem drinnen", "mehr als vor zwei Monaten"} {
		if !strings.Contains(text, want) {
			t.Errorf("winter statements should say %q, got %q", want, text)
		}
	}
	for _, not := range []string{"weniger unterwegs", "unter dem von"} {
		if strings.Contains(text, not) {
			t.Errorf("winter statements say %q although more was trained: %q", not, text)
		}
	}
}

func TestFewerKmInTheSameTimeIsNotRidingLess(t *testing.T) {
	w := weeks(8, func(i int) float64 {
		if i >= 4 {
			return 50
		}
		return 80
	}, func(int) float64 { return 25 })
	for i := 4; i < 8; i++ {
		// The missing km went to a trainer hour, a minority of the week: same total time, no trainer winter.
		w[i].MovingSeconds += int((80.0 - 50.0) / 25 * 3600)
		w[i].IndoorMovingSeconds = int((80.0 - 50.0) / 25 * 3600)
	}
	if text := statementText(progressStatements(w)); strings.Contains(text, "weniger unterwegs") {
		t.Errorf("km went to the trainer, not lost: %q", text)
	}
}

func TestMostlyIndoorNeedsMostRecentHoursOnTheTrainer(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	monday := mondayOfWeek(now)
	recent := []Week{
		{Start: monday.AddDate(0, 0, -7*5), MovingSeconds: 10 * 3600}, // outside the window
		{Start: monday.AddDate(0, 0, -7), MovingSeconds: 3600, IndoorMovingSeconds: 3600},
		{Start: monday, MovingSeconds: 3 * 3600, IndoorMovingSeconds: 2 * 3600},
	}
	if !mostlyIndoor(recent, now) {
		t.Errorf("3 of 4 recent hours on the trainer should count as mostly indoor")
	}
	recent[2].IndoorMovingSeconds = 0
	if mostlyIndoor(recent, now) {
		t.Errorf("1 of 4 recent hours on the trainer is not mostly indoor")
	}
}
