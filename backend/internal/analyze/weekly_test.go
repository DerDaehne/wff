package analyze

import (
	"strings"
	"testing"
	"time"
)

// weeks builds n weekly blocks; speedKmh and km may vary per index so a trend
// can be shaped.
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

// The whole point of the view: seeing that you got faster.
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

// Without two comparable blocks there is nothing to compare, and saying so
// beats inventing a direction.
func TestProgressNeedsTwoBlocks(t *testing.T) {
	got := progressStatements(weeks(5, func(int) float64 { return 100 }, func(int) float64 { return 26 }))
	if len(got) != 1 || got[0].Kind != "hint_history" {
		t.Fatalf("trend claimed from 5 weeks: %+v", got)
	}
	if !strings.Contains(got[0].Text, "8 Wochen") {
		t.Errorf("the note should say how many weeks are needed, got %q", got[0].Text)
	}
}

// Weekly speed is distance over time for the whole week — otherwise a short
// spin counts as much as a long tour.
func TestBlockSpeedIsDistanceOverTime(t *testing.T) {
	block := []Week{
		{DistanceMeters: 10_000, MovingSeconds: 1800},   // 20 km/h
		{DistanceMeters: 100_000, MovingSeconds: 12000}, // 30 km/h
	}
	got := blockSpeed(block)
	// 110 km over 13800 s = 28.7 km/h. The naive mean of the two weeks' own
	// averages would be 25 — the half-hour spin would count as much as the
	// three-hour ride.
	if got < 28.5 || got > 28.9 {
		t.Errorf("blockSpeed = %.2f km/h, want ~28.7 (total distance over total time)", got)
	}
}

// currentStreakWeeks (#655): consecutive weeks with a ride, counted back from
// the most recent one present — a gap of more than 7 days between
// neighbouring entries ends the streak.
func TestCurrentStreakWeeks(t *testing.T) {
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

	// #655 regression: the streak used to be read straight off the data with
	// no check against the calendar at all, so a rider who stopped weeks ago
	// (but whose last active week was still inside the progressWeeks window)
	// kept seeing their old streak forever.
	t.Run("a streak that's over doesn't keep counting", func(t *testing.T) {
		w := weeks(5, func(int) float64 { return 50 }, func(int) float64 { return 25 })
		lastActive := w[len(w)-1].Start
		t.Run("still within the grace week", func(t *testing.T) {
			now := lastActive.AddDate(0, 0, 7) // one week later, same as the grace boundary
			if got := currentStreakWeeks(w, now); got != 5 {
				t.Errorf("currentStreakWeeks = %d, want 5 (streak survives the week right after)", got)
			}
		})
		t.Run("a full week with nothing logged ends it", func(t *testing.T) {
			// lastActive+7..+13 is still the grace week (W1) — the streak only
			// actually breaks once that whole week has gone by with no ride,
			// i.e. once "now" reaches the week after it (+14).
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
	})
}

func TestMondayOfWeek(t *testing.T) {
	// A Thursday should truncate back to the Monday of the same ISO week.
	thursday := time.Date(2026, 1, 8, 15, 30, 0, 0, time.UTC)
	want := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	if got := mondayOfWeek(thursday); !got.Equal(want) {
		t.Errorf("mondayOfWeek(%v) = %v, want %v", thursday, got, want)
	}
	// A Sunday belongs to the ISO week that started the Monday before it, not
	// the one about to start — Go's Weekday() calls Sunday 0, which is
	// exactly the off-by-one this function exists to avoid.
	sunday := time.Date(2026, 1, 11, 8, 0, 0, 0, time.UTC)
	if got := mondayOfWeek(sunday); !got.Equal(want) {
		t.Errorf("mondayOfWeek(%v) = %v, want %v", sunday, got, want)
	}
	// Already a Monday at midnight: identity.
	if got := mondayOfWeek(want); !got.Equal(want) {
		t.Errorf("mondayOfWeek(%v) = %v, want %v (identity)", want, got, want)
	}
}

// Minutes on a trainer went no km (#1956): the speed is over the time
// outside only, and a block without a ride outside has none.
func TestBlockSpeedOutsideOnly(t *testing.T) {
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

// A winter on the trainer (#1956, #1958): more hours than in autumn, almost
// no km. The weeks are compared by time, nothing says "slower" or "less".
func TestProgressStatementsTrainerWinter(t *testing.T) {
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

// Fewer km are only "weniger unterwegs" if the time went down too (#1956).
func TestProgressStatementsFewerKmSameTime(t *testing.T) {
	w := weeks(8, func(i int) float64 {
		if i >= 4 {
			return 50
		}
		return 80
	}, func(int) float64 { return 25 })
	for i := 4; i < 8; i++ {
		// Same total time as before: the missing km went to a trainer hour,
		// a minority of the week, so it is no trainer winter yet.
		w[i].MovingSeconds += int((80.0 - 50.0) / 25 * 3600)
		w[i].IndoorMovingSeconds = int((80.0 - 50.0) / 25 * 3600)
	}
	if text := statementText(progressStatements(w)); strings.Contains(text, "weniger unterwegs") {
		t.Errorf("km went to the trainer, not lost: %q", text)
	}
}

func TestMostlyIndoor(t *testing.T) {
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
