package analyze

import (
	"testing"
	"time"
)

// Rides 7 days apart open consecutive weeks on any weekday; the first is out of the window, the last 3 indoor.
var weeklyProgressRides = []struct {
	daysAgo     int
	ride        characterizationRide
	zoneSamples bool
}{
	{daysAgo: 210, ride: characterizationRide{movingSeconds: 3600, distanceMeters: new(100000.0)}},
	{daysAgo: 59, ride: characterizationRide{movingSeconds: 3600, distanceMeters: new(30000.0),
		elevationGainMeters: new(300.0), tss: new(60.0), avgHeartRate: new(140.0)}},
	{daysAgo: 52, ride: characterizationRide{movingSeconds: 3600, distanceMeters: new(29000.0),
		elevationGainMeters: new(250.0), tss: new(55.0), avgHeartRate: new(141.0)}},
	{daysAgo: 45, ride: characterizationRide{movingSeconds: 3600, distanceMeters: new(31000.0),
		elevationGainMeters: new(280.0), tss: new(58.0), avgHeartRate: new(139.0)}},
	{daysAgo: 38, ride: characterizationRide{movingSeconds: 3600, distanceMeters: new(30500.0),
		elevationGainMeters: new(260.0), tss: new(57.0), avgHeartRate: new(140.0)}},
	{daysAgo: 31, ride: characterizationRide{movingSeconds: 3600, distanceMeters: new(30000.0),
		elevationGainMeters: new(270.0), tss: new(56.0), avgHeartRate: new(142.0)}},
	{daysAgo: 24, ride: characterizationRide{movingSeconds: 3600, distanceMeters: new(32000.0),
		elevationGainMeters: new(290.0), tss: new(62.0), avgHeartRate: new(138.0)}},
	{daysAgo: 17, ride: characterizationRide{movingSeconds: 5400, tss: new(70.0), avgHeartRate: new(135.0),
		indoor: true}},
	{daysAgo: 10, ride: characterizationRide{movingSeconds: 5400, distanceMeters: new(0.0), tss: new(72.0),
		avgHeartRate: new(136.0), maxHeartRate: new(180.0), indoor: true}, zoneSamples: true},
	{daysAgo: 3, ride: characterizationRide{movingSeconds: 4800, tss: new(65.0), avgHeartRate: new(134.0),
		indoor: true}},
}

// 3.5 h of pulse every 5 s, against the assumed 166 bpm threshold (92 % of 180): four of the five bands.
var weeklyProgressZoneSamples = []characterizationSamples{
	{count: 1800, heartRate: new(125)},
	{count: 360, heartRate: new(140)},
	{count: 240, heartRate: new(160)},
	{count: 120, heartRate: new(170)},
}

func TestWeeklyProgressSumsTheWeeksAndSaysWhatTheyMean(t *testing.T) {
	c := openCharacterizationDB(t)
	now := time.Now().UTC().Truncate(time.Second)
	userID := c.user("rider-a")
	c.exec(`UPDATE users SET birth_year = 1980 WHERE id = $1`, userID)
	var inWindow []time.Time
	for _, w := range weeklyProgressRides {
		ride := w.ride
		ride.startedAt = now.AddDate(0, 0, -w.daysAgo)
		id := c.ride(userID, ride)
		if w.zoneSamples {
			c.samples(id, ride.startedAt, 5, weeklyProgressZoneSamples...)
		}
		if w.daysAgo < 112 {
			inWindow = append(inWindow, ride.startedAt)
		}
	}

	progress, err := WeeklyProgress(c.ctx, c.pool, userID)
	if err != nil {
		t.Fatalf("WeeklyProgress: %v", err)
	}
	assertWeekStarts(t, "weeks", progress.Weeks, func(w Week) time.Time { return w.Start }, inWindow)
	assertWeekStarts(t, "endurance weeks", progress.Endurance.Weeks,
		func(w EnduranceWeek) time.Time { return w.Start }, inWindow[:6])
	for i := range progress.Weeks {
		progress.Weeks[i].Start = time.Time{}
	}
	for i := range progress.Endurance.Weeks {
		progress.Endurance.Weeks[i].Start = time.Time{}
	}
	assertCharacterizationJSON(t, progress, weeklyProgressGolden)
}

// assertWeekStarts checks that each entry starts on the Monday (UTC) of the matching ride.
func assertWeekStarts[W any](t *testing.T, what string, weeks []W, start func(W) time.Time, rides []time.Time) {
	t.Helper()
	if len(weeks) != len(rides) {
		t.Fatalf("%s: %d entries, want %d", what, len(weeks), len(rides))
	}
	for i, w := range weeks {
		ride := rides[i].UTC()
		monday := time.Date(ride.Year(), ride.Month(), ride.Day()-(int(ride.Weekday())+6)%7, 0, 0, 0, 0, time.UTC)
		if !start(w).Equal(monday) {
			t.Errorf("%s[%d] starts %v, want %v (Monday of the ride on %v)", what, i, start(w), monday, ride)
		}
	}
}

const weeklyProgressGolden = `{
  "weeks": [
    {
      "start": "0001-01-01T00:00:00Z",
      "rides": 1,
      "distance_meters": 30000,
      "moving_seconds": 3600,
      "indoor_moving_seconds": 0,
      "elevation_gain_meters": 300,
      "tss": 60,
      "avg_speed_kmh": 30.000000000000004
    },
    {
      "start": "0001-01-01T00:00:00Z",
      "rides": 1,
      "distance_meters": 29000,
      "moving_seconds": 3600,
      "indoor_moving_seconds": 0,
      "elevation_gain_meters": 250,
      "tss": 55,
      "avg_speed_kmh": 29
    },
    {
      "start": "0001-01-01T00:00:00Z",
      "rides": 1,
      "distance_meters": 31000,
      "moving_seconds": 3600,
      "indoor_moving_seconds": 0,
      "elevation_gain_meters": 280,
      "tss": 58,
      "avg_speed_kmh": 31
    },
    {
      "start": "0001-01-01T00:00:00Z",
      "rides": 1,
      "distance_meters": 30500,
      "moving_seconds": 3600,
      "indoor_moving_seconds": 0,
      "elevation_gain_meters": 260,
      "tss": 57,
      "avg_speed_kmh": 30.499999999999996
    },
    {
      "start": "0001-01-01T00:00:00Z",
      "rides": 1,
      "distance_meters": 30000,
      "moving_seconds": 3600,
      "indoor_moving_seconds": 0,
      "elevation_gain_meters": 270,
      "tss": 56,
      "avg_speed_kmh": 30.000000000000004
    },
    {
      "start": "0001-01-01T00:00:00Z",
      "rides": 1,
      "distance_meters": 32000,
      "moving_seconds": 3600,
      "indoor_moving_seconds": 0,
      "elevation_gain_meters": 290,
      "tss": 62,
      "avg_speed_kmh": 32
    },
    {
      "start": "0001-01-01T00:00:00Z",
      "rides": 1,
      "distance_meters": 0,
      "moving_seconds": 5400,
      "indoor_moving_seconds": 5400,
      "elevation_gain_meters": 0,
      "tss": 70,
      "avg_speed_kmh": null
    },
    {
      "start": "0001-01-01T00:00:00Z",
      "rides": 1,
      "distance_meters": 0,
      "moving_seconds": 5400,
      "indoor_moving_seconds": 5400,
      "elevation_gain_meters": 0,
      "tss": 72,
      "avg_speed_kmh": null
    },
    {
      "start": "0001-01-01T00:00:00Z",
      "rides": 1,
      "distance_meters": 0,
      "moving_seconds": 4800,
      "indoor_moving_seconds": 4800,
      "elevation_gain_meters": 0,
      "tss": 65,
      "avg_speed_kmh": null
    }
  ],
  "statements": [
    {
      "text": "Du trainierst gerade vor allem drinnen — und mehr als vor zwei Monaten. Genau so bleibt die Form über den Winter. Drinnen zählen Zeit und Puls, nicht Kilometer.",
      "metric": "5,3 h in 4 Wochen · davor 4,0 h, davon drinnen 4,3 h",
      "metrics": [
        {
          "value": "5,3",
          "unit": "h",
          "label": "Letzte 4 Wochen"
        },
        {
          "value": "4,0",
          "unit": "h",
          "label": "Davor"
        }
      ],
      "kind": "trend"
    },
    {
      "text": "Du fährst inzwischen im Schnitt 1,9 km/h schneller als vor zwei Monaten. Tempo hängt allerdings auch an Wind, Steigung und Strecke — über mehrere Wochen gemittelt ist es ein guter Hinweis, aber kein Beweis.",
      "metric": "⌀ 32,0 km/h zuletzt · 30,1 km/h davor",
      "metrics": [
        {
          "value": "32,0",
          "unit": "km/h",
          "label": "Zuletzt"
        },
        {
          "value": "30,1",
          "unit": "km/h",
          "label": "Davor"
        }
      ],
      "kind": "trend"
    }
  ],
  "endurance": {
    "weeks": [
      {
        "start": "0001-01-01T00:00:00Z",
        "rides": 1,
        "value": 21.42857142857143
      },
      {
        "start": "0001-01-01T00:00:00Z",
        "rides": 1,
        "value": 20.567375886524825
      },
      {
        "start": "0001-01-01T00:00:00Z",
        "rides": 1,
        "value": 22.302158273381295
      },
      {
        "start": "0001-01-01T00:00:00Z",
        "rides": 1,
        "value": 21.785714285714285
      },
      {
        "start": "0001-01-01T00:00:00Z",
        "rides": 1,
        "value": 21.126760563380284
      },
      {
        "start": "0001-01-01T00:00:00Z",
        "rides": 1,
        "value": 23.18840579710145
      }
    ],
    "from_power": false,
    "unit": "km/h je 100 Schläge",
    "statements": [
      {
        "text": "Für einen Ausdauer-Vergleich zählen nur Fahrten, die untereinander vergleichbar sind: ruhig gefahren, mindestens eine halbe Stunde, mit Puls aufgezeichnet und von ähnlicher Länge. Davon liegen aus den letzten vier Wochen 1 vor und aus den vier davor 4 — nötig sind je 3. Mehr ruhige Grundlagenfahrten in ähnlichem Umfang füllen das von allein.",
        "kind": "hint_history"
      }
    ]
  },
  "zones": {
    "zones": [
      {
        "key": "recovery",
        "name": "Ganz locker",
        "meaning": "Erholung. Hier passiert kein Trainingsreiz — und genau das ist der Zweck: du könntest mühelos nebenher reden.",
        "seconds": 8995,
        "share": 0.7141722905915046
      },
      {
        "key": "endurance",
        "name": "Grundlage",
        "meaning": "Der Bereich, in dem Ausdauer wächst. Du kannst in ganzen Sätzen reden und stundenlang so weiterfahren.",
        "seconds": 1800,
        "share": 0.14291385470424772
      },
      {
        "key": "tempo",
        "name": "Zügig",
        "meaning": "Fühlt sich nach Training an und ist doch der teuerste Kompromiss: zu hart, um sich zu erholen, zu leicht für einen echten Reiz.",
        "seconds": 0,
        "share": 0
      },
      {
        "key": "threshold",
        "name": "Schwelle",
        "meaning": "Knapp an der Grenze, die du etwa eine Stunde halten kannst. Reden geht nur noch in Wortfetzen.",
        "seconds": 1200,
        "share": 0.09527590313616514
      },
      {
        "key": "vo2",
        "name": "Ganz hart",
        "meaning": "Über deiner Schwelle. Nur in kurzen Intervallen haltbar, und danach brauchst du echte Erholung.",
        "seconds": 600,
        "share": 0.04763795156808257
      }
    ],
    "total_seconds": 12595,
    "statements": [
      {
        "text": "Deine Verteilung passt: 86 % locker, 14 % hart, wenig dazwischen. Genau so ist Training am wirksamsten — der Großteil ruhig, ein kleiner Teil richtig hart.",
        "metric": "86 % locker · 0 % zügig · 14 % hart · 3:29 h Puls aufgezeichnet",
        "kind": "zones"
      }
    ],
    "assumed": true
  },
  "lifetime_distance_meters": 282500,
  "mostly_indoor": true,
  "current_streak_weeks": 9
}`
