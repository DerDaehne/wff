package analyze

import (
	"testing"
	"time"
)

// characterizationBlocks is four weeks like earlier followed by four weeks like recent.
func characterizationBlocks(earlier, recent Week) []Week {
	return []Week{earlier, earlier, earlier, earlier, recent, recent, recent, recent}
}

var characterizationNow = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

// characterizationPowerRides are three rides per four-week block, at the given watts and pulse.
func characterizationPowerRides(earlierWatts, recentWatts, heartRate float64) []ComparableRide {
	var rides []ComparableRide
	for _, daysAgo := range []int{40, 35, 30, 13, 8, 3} {
		watts := earlierWatts
		if daysAgo < 28 {
			watts = recentWatts
		}
		rides = append(rides, ComparableRide{Start: characterizationNow.AddDate(0, 0, -daysAgo),
			MovingSeconds: 3600, AvgHeartRate: heartRate, NormalizedPower: new(watts)})
	}
	return rides
}

var trendVerdictCharacterizations = []struct {
	name    string
	verdict func() any
	golden  string
}{
	{"a trainer winter with less time than before says so", func() any {
		return progressStatements(characterizationBlocks(
			Week{MovingSeconds: 3 * 3600, DistanceMeters: 90000},
			Week{MovingSeconds: 2 * 3600, IndoorMovingSeconds: 5400, DistanceMeters: 15000}))
	}, trendLessWinterGolden},
	{"a trainer winter with about as much time as before says so", func() any {
		return progressStatements(characterizationBlocks(
			Week{MovingSeconds: 3 * 3600, DistanceMeters: 90000},
			Week{MovingSeconds: 3 * 3600, IndoorMovingSeconds: 9000, DistanceMeters: 15000}))
	}, trendEqualWinterGolden},
	{"weeks with nothing to compare get the steady-state statement", func() any {
		return progressStatements(characterizationBlocks(
			Week{MovingSeconds: 3600, IndoorMovingSeconds: 3600},
			Week{MovingSeconds: 3600, DistanceMeters: 30000}))
	}, trendNothingToCompareGolden},
	{"less power per heartbeat than before is a decline in watts", func() any {
		return enduranceStatements(characterizationPowerRides(200, 180, 140), true, characterizationNow)
	}, enduranceDeclineGolden},
	{"rides without a pulse give no endurance verdict", func() any {
		return enduranceStatements(characterizationPowerRides(200, 180, 0), true, characterizationNow)
	}, `null`},
	{"a mostly easy week with some hard riding is nudged towards 80 % easy", func() any {
		return WeeklyZones([]int{3000, 5000, 2000, 500, 300})
	}, zonesMostlyEasyGolden},
}

func TestTrendVerdictsPinnedBeforeTheirRefactor(t *testing.T) {
	for _, tc := range trendVerdictCharacterizations {
		t.Run(tc.name, func(t *testing.T) {
			assertCharacterizationJSON(t, tc.verdict(), tc.golden)
		})
	}
}

const trendLessWinterGolden = `[
  {
    "text": "Du trainierst gerade vor allem drinnen, insgesamt etwas weniger als vor zwei Monaten. Auch kürzere Einheiten auf dem Trainer halten die Form, wenn sie regelmäßig sind. Drinnen zählen Zeit und Puls, nicht Kilometer.",
    "metric": "8,0 h in 4 Wochen · davor 12,0 h, davon drinnen 6,0 h",
    "metrics": [
      {
        "value": "8,0",
        "unit": "h",
        "label": "Letzte 4 Wochen"
      },
      {
        "value": "12,0",
        "unit": "h",
        "label": "Davor"
      }
    ],
    "kind": "trend"
  },
  {
    "text": "Dein Tempo ist über die letzten Wochen etwa gleich geblieben. Tempo hängt allerdings auch an Wind, Steigung und Strecke — über mehrere Wochen gemittelt ist es ein guter Hinweis, aber kein Beweis.",
    "metric": "⌀ 30,0 km/h zuletzt · 30,0 km/h davor",
    "metrics": [
      {
        "value": "30,0",
        "unit": "km/h",
        "label": "Zuletzt"
      },
      {
        "value": "30,0",
        "unit": "km/h",
        "label": "Davor"
      }
    ],
    "kind": "trend"
  }
]`

const trendEqualWinterGolden = `[
  {
    "text": "Du trainierst gerade vor allem drinnen, etwa so viel wie vor zwei Monaten. Drinnen zählen Zeit und Puls, nicht Kilometer.",
    "metric": "12,0 h in 4 Wochen · davor 12,0 h, davon drinnen 10,0 h",
    "metrics": [
      {
        "value": "12,0",
        "unit": "h",
        "label": "Letzte 4 Wochen"
      },
      {
        "value": "12,0",
        "unit": "h",
        "label": "Davor"
      }
    ],
    "kind": "trend"
  },
  {
    "text": "Dein Tempo ist über die letzten Wochen etwa gleich geblieben. Tempo hängt allerdings auch an Wind, Steigung und Strecke — über mehrere Wochen gemittelt ist es ein guter Hinweis, aber kein Beweis.",
    "metric": "⌀ 30,0 km/h zuletzt · 30,0 km/h davor",
    "metrics": [
      {
        "value": "30,0",
        "unit": "km/h",
        "label": "Zuletzt"
      },
      {
        "value": "30,0",
        "unit": "km/h",
        "label": "Davor"
      }
    ],
    "kind": "trend"
  }
]`

const trendNothingToCompareGolden = `[
  {
    "text": "Umfang und Tempo bewegen sich seit Wochen im selben Rahmen. Für einen Sprung nach oben braucht es entweder mehr Kilometer oder härtere Einheiten.",
    "kind": "trend"
  }
]`

const enduranceDeclineGolden = `[
  {
    "text": "Bei gleichem Puls kommt zurzeit rund 10 % weniger Leistung heraus als vor zwei Monaten. Das passiert nach einer Pause, in einer harten Trainingsphase oder wenn du müde fährst — und es geht mit ruhigen, regelmäßigen Fahrten wieder zurück.",
    "metric": "128,6 W je 100 Schläge · davor 142,9 · 6 vergleichbare Fahrten",
    "metrics": [
      {
        "value": "128,6",
        "unit": "W/100 Schläge",
        "label": "Jetzt"
      },
      {
        "value": "142,9",
        "unit": "W/100 Schläge",
        "label": "Davor"
      }
    ],
    "kind": "endurance_trend"
  }
]`

const zonesMostlyEasyGolden = `{
  "zones": [
    {
      "key": "recovery",
      "name": "Ganz locker",
      "meaning": "Erholung. Hier passiert kein Trainingsreiz — und genau das ist der Zweck: du könntest mühelos nebenher reden.",
      "seconds": 3000,
      "share": 0.2777777777777778
    },
    {
      "key": "endurance",
      "name": "Grundlage",
      "meaning": "Der Bereich, in dem Ausdauer wächst. Du kannst in ganzen Sätzen reden und stundenlang so weiterfahren.",
      "seconds": 5000,
      "share": 0.46296296296296297
    },
    {
      "key": "tempo",
      "name": "Zügig",
      "meaning": "Fühlt sich nach Training an und ist doch der teuerste Kompromiss: zu hart, um sich zu erholen, zu leicht für einen echten Reiz.",
      "seconds": 2000,
      "share": 0.18518518518518517
    },
    {
      "key": "threshold",
      "name": "Schwelle",
      "meaning": "Knapp an der Grenze, die du etwa eine Stunde halten kannst. Reden geht nur noch in Wortfetzen.",
      "seconds": 500,
      "share": 0.046296296296296294
    },
    {
      "key": "vo2",
      "name": "Ganz hart",
      "meaning": "Über deiner Schwelle. Nur in kurzen Intervallen haltbar, und danach brauchst du echte Erholung.",
      "seconds": 300,
      "share": 0.027777777777777776
    }
  ],
  "total_seconds": 10800,
  "statements": [
    {
      "text": "Du fährst 74 % locker und 7 % hart. Etwas mehr Ruhe in den lockeren Fahrten würde die harten besser wirken lassen — angepeilt sind rund 80 % locker.",
      "metric": "74 % locker · 19 % zügig · 7 % hart · 3:00 h Puls aufgezeichnet",
      "kind": "zones"
    }
  ]
}`
