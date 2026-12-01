package analyze

import (
	"testing"
	"time"
)

func TestDataGapsAskForAMaximalEffortWhenTheHardestPulseIsImplausible(t *testing.T) {
	c := openCharacterizationDB(t)
	userID := c.user("rider-a")
	c.exec(`UPDATE users SET birth_year = 1980, sex = 'male' WHERE id = $1`, userID)
	c.ride(userID, characterizationRide{startedAt: time.Now().UTC().AddDate(0, 0, -5), movingSeconds: 3600,
		distanceMeters: new(25000.0), elevationGainMeters: new(10.0), avgHeartRate: new(120.0),
		maxHeartRate: new(130.0)})

	gaps, err := DataGaps(c.ctx, c.pool, userID, Estimates{})
	if err != nil {
		t.Fatalf("DataGaps: %v", err)
	}
	assertCharacterizationJSON(t, gaps, dataGapsMaxEffortGolden)
}

const dataGapsMaxEffortGolden = `[
  {
    "key": "weight",
    "unlocks": "Wie viel Kraft du am Berg trittst — in Watt, ohne Leistungsmesser.",
    "instruction": "Trag dein Körpergewicht oben ein. Mehr braucht es nicht: aus deinem Tempo am Anstieg und deinem Gewicht lässt sich überschlagen, wie viel du getreten hast."
  },
  {
    "key": "threshold",
    "unlocks": "Wie hart eine Fahrt für dich war, und damit deine Trainingsbelastung, Fitness und Form.",
    "instruction": "Such dir eine Strecke, auf der du 20 Minuten am Stück fahren kannst, ohne anhalten zu müssen — leicht ansteigend ist ideal, weil dein Tempo dann von allein gleichmäßig bleibt. Fahr so schnell, wie du es gerade noch 20 Minuten durchhältst: am Ende soll es richtig wehtun, aber du sollst nicht schon vorher einbrechen. Danach lädst du die Fahrt hoch wie immer."
  },
  {
    "key": "max_effort",
    "unlocks": "Pulsbereiche, auch ganz ohne eigenen Schwellentest.",
    "instruction": "Dein bisher höchster aufgezeichneter Puls (130) sieht nicht nach einer echten Ausbelastung aus — dafür warst du noch nie hart genug unterwegs. Bau einmal ein paar ganz kurze, maximale Antritte ein: aus dem Sattel 15 bis 20 Sekunden lang sprinten, zwei- bis dreimal mit ein paar Minuten Pause dazwischen. Danach lädst du die Fahrt hoch wie immer."
  },
  {
    "key": "climb",
    "unlocks": "Deine Kletterrate — die einzige harte Leistungszahl, die ganz ohne Messgerät geht.",
    "instruction": "Nimm einmal eine Strecke mit einem längeren Anstieg mit: mindestens einen halben Kilometer am Stück bergauf und rund 30 Höhenmeter. Wie schnell du hochkommst, ist über Monate hinweg vergleichbar — anders als dein Schnitt in der Ebene."
  }
]`
