package analyze

import (
	"testing"
	"time"
)

// rideStoryCharacterizations pin whole stories, statement order included.
var rideStoryCharacterizations = []struct {
	name   string
	facts  RideFacts
	golden string
}{
	{"a pulse ride with every fact tells all of it, hints last", RideFacts{
		DistanceMeters: new(52300.0), ElapsedSeconds: 7800, MovingSeconds: 7200,
		ElevationGainMeters: new(640.0), IntensityFactor: new(0.84), TSS: new(95.0), LoadAssumed: true,
		HeadwindMps: new(2.4), TemperatureCelsius: new(5.0),
		PriorTSS: []float64{60, 70, 80}, PriorSpeedsKmh: []float64{22, 23, 24},
		StartedAt: time.Date(2026, 3, 14, 9, 30, 0, 0, time.Local), WeightKg: new(78.0),
		PrimaryMetric: MetricSpeed, Endurance: &Efficiency{Factor: 0.18, DecouplingPct: 3.4},
		Zones:        rideStoryZones(1200, 4800, 800, 200, 0),
		AvgHeartRate: new(142.0), BirthYear: new(1980), Sex: new(SexMale),
		Milestones: MilestoneFacts{LongestPriorMeters: new(50000.0), MostClimbingPriorMeters: new(600.0)},
	}, rideStoryEveryFactGolden},
	{"a GPS ride without its own climbing takes it from the course", RideFacts{
		DistanceMeters: new(30000.0), ElapsedSeconds: 4000, MovingSeconds: 3600,
		IntensityFactor: new(0.7), TSS: new(55.0), FromPower: true, TemperatureCelsius: new(29.0),
		WeightKg: new(70.0), Course: &CourseStats{DistanceMeters: 29800, ElevationGainMeters: 420,
			ClimbDistanceShare: 0.3, SteepestGradePct: 7.5, HasTerrain: true, HeadwindShare: 0.45,
			TailwindShare: 0.3, CrosswindShare: 0.25, HeadwindOnClimbShare: 0.6, MeanWindSpeedMps: 4.2,
			WindFromDeg: 260, HasWind: true, BestClimb: &Climb{DistanceMeters: 2400, GainMeters: 180,
				GradePct: 7.5, Seconds: 720, VAM: 900}},
	}, rideStoryCourseGolden},
	{"an interval ride is told as one, without an endurance verdict", RideFacts{
		DistanceMeters: new(25000.0), ElapsedSeconds: 3600, MovingSeconds: 3500,
		IntensityFactor: new(0.86), TSS: new(70.0), Endurance: &Efficiency{Factor: 0.2, DecouplingPct: 8},
		Zones: rideStoryZones(1800, 600, 300, 300, 600),
	}, rideStoryIntervalGolden},
}

func rideStoryZones(seconds ...int) *ZoneDistribution {
	d, _ := RideZones(seconds)
	return &d
}

func TestRideStoryOfRidesUsingEveryFact(t *testing.T) {
	for _, tc := range rideStoryCharacterizations {
		t.Run(tc.name, func(t *testing.T) {
			assertCharacterizationJSON(t, RideStory(tc.facts), tc.golden)
		})
	}
}

const rideStoryEveryFactGolden = `{
  "title": "Grundlagenfahrt",
  "subtitle": "Samstag, 14. März · 09:30",
  "stats": [
    {
      "value": "26,2",
      "unit": "km/h",
      "label": "⌀ Tempo"
    },
    {
      "value": "52,3",
      "unit": "km",
      "label": "Distanz"
    },
    {
      "value": "2:10",
      "unit": "h",
      "label": "Dauer"
    }
  ],
  "detail_stats": [
    {
      "value": "52,3",
      "unit": "km",
      "label": "Distanz"
    },
    {
      "value": "2:10",
      "unit": "h",
      "label": "Dauer"
    },
    {
      "value": "26,2",
      "unit": "km/h",
      "label": "⌀ Tempo"
    },
    {
      "value": "142",
      "unit": "bpm",
      "label": "⌀ Puls"
    },
    {
      "value": "95",
      "unit": "",
      "label": "Belastung (geschätzt)"
    },
    {
      "value": "640",
      "unit": "hm",
      "label": "Anstieg"
    },
    {
      "value": "3,4",
      "unit": "%",
      "label": "Abfall 2. Hälfte"
    },
    {
      "value": "0,84",
      "unit": "",
      "label": "Intensität (IF)"
    }
  ],
  "gauge": {
    "percent": 84,
    "label": "84 % deines Schwellenpulses",
    "caption": "aus deinem Puls geschätzt"
  },
  "statements": [
    {
      "text": "Ein gleichmäßiges, gut haltbares Tempo — die Intensität, in der Ausdauer aufgebaut wird.",
      "metric": "Intensität (IF) 0,84 · aus deinem Puls geschätzt",
      "metrics": [
        {
          "value": "0,84",
          "unit": "",
          "label": "Intensität (IF)"
        }
      ],
      "kind": "effort"
    },
    {
      "text": "Ein solider Trainingsreiz, den du über Nacht wegsteckst.",
      "metric": "Belastung (TSS) 95",
      "metrics": [
        {
          "value": "95",
          "unit": "",
          "label": "Belastung (TSS)"
        }
      ],
      "kind": "load"
    },
    {
      "text": "Du bist im Schnitt 26,2 km/h gefahren — und das auf einer Strecke mit 12 Höhenmetern pro Kilometer, wo dasselbe Tempo mehr Arbeit ist als in der Ebene. Das ist schneller als auf deinen letzten Fahrten.",
      "metric": "⌀ 26,2 km/h · 52,3 km",
      "metrics": [
        {
          "value": "26,2",
          "unit": "km/h",
          "label": "⌀ Tempo"
        },
        {
          "value": "52,3",
          "unit": "km",
          "label": "Distanz"
        }
      ],
      "kind": "pace"
    },
    {
      "text": "Du hast diese Fahrt bis zum Schluss gleichmäßig durchgezogen — dein Puls ist gegen Ende nicht davongelaufen. Das ist das Zeichen einer belastbaren Grundlage.",
      "metric": "3,4 % Abfall in der zweiten Hälfte · aus Tempo und Puls",
      "metrics": [
        {
          "value": "3,4",
          "unit": "%",
          "label": "Abfall in der 2. Hälfte"
        }
      ],
      "kind": "endurance"
    },
    {
      "text": "Diese Fahrt hat dich etwa 1700 Kilokalorien gekostet. Das ist eine Schätzung aus deinem Puls, nicht eine Messung — je nach Tagesform liegt der echte Wert gut ein Fünftel darüber oder darunter.",
      "metric": "aus Puls, Gewicht und Alter (46) · Formel nach Keytel",
      "metrics": [
        {
          "value": "1700",
          "unit": "kcal",
          "label": ""
        }
      ],
      "kind": "calories"
    },
    {
      "text": "Den größten Teil der Fahrt lag dein Puls im Bereich „Grundlage\". Der Bereich, in dem Ausdauer wächst. Du kannst in ganzen Sätzen reden und stundenlang so weiterfahren.",
      "metric": "1:20 h davon · 1:56 h Puls aufgezeichnet",
      "metrics": [
        {
          "value": "1:20 h",
          "unit": "",
          "label": "Grundlage"
        },
        {
          "value": "1:56 h",
          "unit": "",
          "label": "Insgesamt aufgezeichnet"
        }
      ],
      "kind": "zones"
    },
    {
      "text": "Im Schnitt hattest du Gegenwind — der kostet Tempo bei gleicher Anstrengung, deine Geschwindigkeit sagt an so einem Tag weniger über deine Form aus.",
      "metric": "⌀ 2,4 m/s Gegenwind",
      "metrics": [
        {
          "value": "2,4",
          "unit": "m/s",
          "label": "Gegenwind"
        }
      ],
      "kind": "context"
    },
    {
      "text": "Die Strecke war hügelig. Bergauf steigt die Anstrengung stark an, auch wenn die Durchschnittsgeschwindigkeit dadurch niedriger aussieht.",
      "metric": "640 Höhenmeter",
      "metrics": [
        {
          "value": "640",
          "unit": "Höhenmeter",
          "label": ""
        }
      ],
      "kind": "context"
    },
    {
      "text": "Es war kalt. In der Kälte kommt der Kreislauf langsamer in Gang, der Puls bleibt am Anfang oft niedriger als die Anstrengung.",
      "metric": "⌀ 5 °C",
      "metrics": [
        {
          "value": "5",
          "unit": "°C",
          "label": "Temperatur"
        }
      ],
      "kind": "context"
    },
    {
      "text": "Deutlich anstrengender als deine üblichen Fahrten.",
      "metric": "Belastung sonst im Mittel 70",
      "metrics": [
        {
          "value": "70",
          "unit": "",
          "label": "Sonst im Mittel"
        }
      ],
      "kind": "comparison"
    },
    {
      "text": "Das war deine bisher längste Fahrt — 2,3 km mehr als deine bisherige weiteste.",
      "metric": "52,3 km · bisher 50,0 km",
      "metrics": [
        {
          "value": "52,3",
          "unit": "km",
          "label": "Neuer Rekord"
        },
        {
          "value": "50,0",
          "unit": "km",
          "label": "Bisher"
        }
      ],
      "kind": "milestone"
    },
    {
      "text": "So viele Höhenmeter wie heute hast du an einem Stück noch nie gesammelt — 40 mehr als bisher.",
      "metric": "640 Höhenmeter · bisher 600",
      "metrics": [
        {
          "value": "640",
          "unit": "Höhenmeter",
          "label": "Neuer Rekord"
        },
        {
          "value": "600",
          "unit": "Höhenmeter",
          "label": "Bisher"
        }
      ],
      "kind": "milestone"
    },
    {
      "text": "Die Belastung dieser Fahrt ist aus deinem Puls geschätzt, mit einer angenommenen Schwellen-Herzfrequenz: 92 % deines höchsten gemessenen Pulses. Trag deine eigene Schwelle im Profil ein, dann werden Belastung, Fitness und Zonen genauer.",
      "metric": "Schwelle angenommen, nicht eingetragen",
      "kind": "estimate"
    }
  ],
  "zones": {
    "zones": [
      {
        "key": "recovery",
        "name": "Ganz locker",
        "meaning": "Erholung. Hier passiert kein Trainingsreiz — und genau das ist der Zweck: du könntest mühelos nebenher reden.",
        "seconds": 1200,
        "share": 0.17142857142857143
      },
      {
        "key": "endurance",
        "name": "Grundlage",
        "meaning": "Der Bereich, in dem Ausdauer wächst. Du kannst in ganzen Sätzen reden und stundenlang so weiterfahren.",
        "seconds": 4800,
        "share": 0.6857142857142857
      },
      {
        "key": "tempo",
        "name": "Zügig",
        "meaning": "Fühlt sich nach Training an und ist doch der teuerste Kompromiss: zu hart, um sich zu erholen, zu leicht für einen echten Reiz.",
        "seconds": 800,
        "share": 0.11428571428571428
      },
      {
        "key": "threshold",
        "name": "Schwelle",
        "meaning": "Knapp an der Grenze, die du etwa eine Stunde halten kannst. Reden geht nur noch in Wortfetzen.",
        "seconds": 200,
        "share": 0.02857142857142857
      },
      {
        "key": "vo2",
        "name": "Ganz hart",
        "meaning": "Über deiner Schwelle. Nur in kurzen Intervallen haltbar, und danach brauchst du echte Erholung.",
        "seconds": 0,
        "share": 0
      }
    ],
    "total_seconds": 7000,
    "statements": [
      {
        "text": "Den größten Teil der Fahrt lag dein Puls im Bereich „Grundlage\". Der Bereich, in dem Ausdauer wächst. Du kannst in ganzen Sätzen reden und stundenlang so weiterfahren.",
        "metric": "1:20 h davon · 1:56 h Puls aufgezeichnet",
        "metrics": [
          {
            "value": "1:20 h",
            "unit": "",
            "label": "Grundlage"
          },
          {
            "value": "1:56 h",
            "unit": "",
            "label": "Insgesamt aufgezeichnet"
          }
        ],
        "kind": "zones"
      }
    ]
  }
}`

const rideStoryCourseGolden = `{
  "title": "Grundlagenfahrt",
  "subtitle": "",
  "stats": [
    {
      "value": "30,0",
      "unit": "km",
      "label": "Distanz"
    },
    {
      "value": "1:06",
      "unit": "h",
      "label": "Dauer"
    },
    {
      "value": "420",
      "unit": "hm",
      "label": "Anstieg"
    }
  ],
  "detail_stats": [
    {
      "value": "30,0",
      "unit": "km",
      "label": "Distanz"
    },
    {
      "value": "1:06",
      "unit": "h",
      "label": "Dauer"
    },
    {
      "value": "30,0",
      "unit": "km/h",
      "label": "⌀ Tempo"
    },
    {
      "value": "55",
      "unit": "",
      "label": "Belastung"
    },
    {
      "value": "420",
      "unit": "hm",
      "label": "Anstieg"
    },
    {
      "value": "0,70",
      "unit": "",
      "label": "Intensität (IF)"
    },
    {
      "value": "45",
      "unit": "%",
      "label": "Gegenwind"
    }
  ],
  "gauge": {
    "percent": 70,
    "label": "70 % Intensität",
    "caption": "aus deiner Leistung"
  },
  "statements": [
    {
      "text": "Ein gleichmäßiges, gut haltbares Tempo — die Intensität, in der Ausdauer aufgebaut wird.",
      "metric": "Intensität (IF) 0,70 · aus deiner Leistung",
      "metrics": [
        {
          "value": "0,70",
          "unit": "",
          "label": "Intensität (IF)"
        }
      ],
      "kind": "effort"
    },
    {
      "text": "Ein solider Trainingsreiz, den du über Nacht wegsteckst.",
      "metric": "Belastung (TSS) 55",
      "metrics": [
        {
          "value": "55",
          "unit": "",
          "label": "Belastung (TSS)"
        }
      ],
      "kind": "load"
    },
    {
      "text": "Du bist im Schnitt 30,0 km/h gefahren — und das auf einer Strecke mit 14 Höhenmetern pro Kilometer, wo dasselbe Tempo mehr Arbeit ist als in der Ebene.",
      "metric": "⌀ 30,0 km/h · 30,0 km",
      "metrics": [
        {
          "value": "30,0",
          "unit": "km/h",
          "label": "⌀ Tempo"
        },
        {
          "value": "30,0",
          "unit": "km",
          "label": "Distanz"
        }
      ],
      "kind": "pace"
    },
    {
      "text": "Dein längster Anstieg ging über 2,4 km bei 7,5 % Steigung. Du bist ihn mit 900 Höhenmetern pro Stunde hochgefahren — diese Kletterrate kannst du direkt mit anderen Fahrten vergleichen, ganz ohne Messgeräte am Rad. Bei deinem Gewicht entspricht das grob 3,3 Watt pro Kilogramm, also rund 229 Watt — überschlagen aus Steigung und Tempo, nicht gemessen.",
      "metric": "900 hm/h · 180 Höhenmeter · 12 min · ≈ 3,3 W/kg",
      "metrics": [
        {
          "value": "2,4",
          "unit": "km",
          "label": "Distanz"
        },
        {
          "value": "7,5",
          "unit": "%",
          "label": "Steigung"
        },
        {
          "value": "12",
          "unit": "min",
          "label": "Dauer"
        },
        {
          "value": "900",
          "unit": "hm/h",
          "label": "Kletterrate"
        },
        {
          "value": "180",
          "unit": "Höhenmeter",
          "label": ""
        },
        {
          "value": "3,3",
          "unit": "W/kg",
          "label": ""
        }
      ],
      "kind": "climb"
    },
    {
      "text": "Auf 45 % der Strecke ging es gegen den Wind — und der Gegenwind lag überwiegend in den Anstiegen. Diese Kombination ist die härteste, die eine Runde zu bieten hat.",
      "metric": "⌀ 4,2 m/s Wind aus Westen · 45 % gegen, 30 % mit",
      "metrics": [
        {
          "value": "4,2",
          "unit": "m/s",
          "label": "⌀ Wind aus Westen"
        },
        {
          "value": "45",
          "unit": "%",
          "label": "Gegenwind"
        },
        {
          "value": "30",
          "unit": "%",
          "label": "Rückenwind"
        }
      ],
      "kind": "context"
    },
    {
      "text": "Auf etwa 30 % der Strecke ging es aufwärts. Bergauf steigt die Anstrengung stark an, auch wenn die Durchschnittsgeschwindigkeit dadurch niedriger aussieht. Die steilste längere Rampe hatte rund 7,5 % Steigung.",
      "metric": "420 Höhenmeter · 14 hm pro km",
      "metrics": [
        {
          "value": "420",
          "unit": "Höhenmeter",
          "label": ""
        },
        {
          "value": "14",
          "unit": "hm/km",
          "label": ""
        }
      ],
      "kind": "context"
    },
    {
      "text": "Es war heiß. Bei Hitze arbeitet der Kreislauf zusätzlich gegen die Wärme — der Puls liegt höher als sonst bei gleichem Tempo.",
      "metric": "⌀ 29 °C",
      "metrics": [
        {
          "value": "29",
          "unit": "°C",
          "label": "Temperatur"
        }
      ],
      "kind": "context"
    },
    {
      "text": "Für einen Vergleich mit deinen sonstigen Fahrten sind es noch zu wenige (0 bisher). Ab ein paar Fahrten mehr kann die App einordnen, ob eine Einheit für dich hart oder normal war.",
      "kind": "hint_history"
    }
  ]
}`

const rideStoryIntervalGolden = `{
  "title": "Intervallfahrt",
  "subtitle": "",
  "stats": [
    {
      "value": "25,0",
      "unit": "km",
      "label": "Distanz"
    },
    {
      "value": "1:00",
      "unit": "h",
      "label": "Dauer"
    },
    {
      "value": "25,7",
      "unit": "km/h",
      "label": "⌀ Tempo"
    }
  ],
  "detail_stats": [
    {
      "value": "25,0",
      "unit": "km",
      "label": "Distanz"
    },
    {
      "value": "1:00",
      "unit": "h",
      "label": "Dauer"
    },
    {
      "value": "25,7",
      "unit": "km/h",
      "label": "⌀ Tempo"
    },
    {
      "value": "70",
      "unit": "",
      "label": "Belastung"
    },
    {
      "value": "0,86",
      "unit": "",
      "label": "Intensität (IF)"
    }
  ],
  "gauge": {
    "percent": 86,
    "label": "86 % deines Schwellenpulses",
    "caption": "aus deinem Puls geschätzt"
  },
  "statements": [
    {
      "text": "Wechselhaft: ein Teil der Fahrt lag klar über deiner Schwelle, der Rest deutlich darunter. Der Schnitt liegt dazwischen und beschreibt keins von beidem.",
      "metric": "Intensität (IF) 0,86 · aus deinem Puls geschätzt",
      "metrics": [
        {
          "value": "0,86",
          "unit": "",
          "label": "Intensität (IF)"
        }
      ],
      "kind": "effort"
    },
    {
      "text": "Ein solider Trainingsreiz, den du über Nacht wegsteckst.",
      "metric": "Belastung (TSS) 70",
      "metrics": [
        {
          "value": "70",
          "unit": "",
          "label": "Belastung (TSS)"
        }
      ],
      "kind": "load"
    },
    {
      "text": "Du bist im Schnitt 25,7 km/h gefahren.",
      "metric": "⌀ 25,7 km/h · 25,0 km",
      "metrics": [
        {
          "value": "25,7",
          "unit": "km/h",
          "label": "⌀ Tempo"
        },
        {
          "value": "25,0",
          "unit": "km",
          "label": "Distanz"
        }
      ],
      "kind": "pace"
    },
    {
      "text": "Diese Fahrt hatte kein einheitliches Tempo: 67 % locker, 8 % zügig, 25 % hart. So sieht es aus, wenn du zwischendurch richtig Gas gegeben hast — der Durchschnittspuls verrät davon nichts, die Aufteilung schon.",
      "metric": "1:00 h Puls aufgezeichnet",
      "metrics": [
        {
          "value": "1:00 h",
          "unit": "",
          "label": "Puls aufgezeichnet"
        }
      ],
      "kind": "zones"
    },
    {
      "text": "Für einen Vergleich mit deinen sonstigen Fahrten sind es noch zu wenige (0 bisher). Ab ein paar Fahrten mehr kann die App einordnen, ob eine Einheit für dich hart oder normal war.",
      "kind": "hint_history"
    }
  ],
  "zones": {
    "zones": [
      {
        "key": "recovery",
        "name": "Ganz locker",
        "meaning": "Erholung. Hier passiert kein Trainingsreiz — und genau das ist der Zweck: du könntest mühelos nebenher reden.",
        "seconds": 1800,
        "share": 0.5
      },
      {
        "key": "endurance",
        "name": "Grundlage",
        "meaning": "Der Bereich, in dem Ausdauer wächst. Du kannst in ganzen Sätzen reden und stundenlang so weiterfahren.",
        "seconds": 600,
        "share": 0.16666666666666666
      },
      {
        "key": "tempo",
        "name": "Zügig",
        "meaning": "Fühlt sich nach Training an und ist doch der teuerste Kompromiss: zu hart, um sich zu erholen, zu leicht für einen echten Reiz.",
        "seconds": 300,
        "share": 0.08333333333333333
      },
      {
        "key": "threshold",
        "name": "Schwelle",
        "meaning": "Knapp an der Grenze, die du etwa eine Stunde halten kannst. Reden geht nur noch in Wortfetzen.",
        "seconds": 300,
        "share": 0.08333333333333333
      },
      {
        "key": "vo2",
        "name": "Ganz hart",
        "meaning": "Über deiner Schwelle. Nur in kurzen Intervallen haltbar, und danach brauchst du echte Erholung.",
        "seconds": 600,
        "share": 0.16666666666666666
      }
    ],
    "total_seconds": 3600,
    "statements": [
      {
        "text": "Diese Fahrt hatte kein einheitliches Tempo: 67 % locker, 8 % zügig, 25 % hart. So sieht es aus, wenn du zwischendurch richtig Gas gegeben hast — der Durchschnittspuls verrät davon nichts, die Aufteilung schon.",
        "metric": "1:00 h Puls aufgezeichnet",
        "metrics": [
          {
            "value": "1:00 h",
            "unit": "",
            "label": "Puls aufgezeichnet"
          }
        ],
        "kind": "zones"
      }
    ]
  }
}`
