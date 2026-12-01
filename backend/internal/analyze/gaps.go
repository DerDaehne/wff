package analyze

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Gap is something the app cannot tell the rider yet, together with the ride
// that would fix it (#612).
//
// The point is the instruction. "Dir fehlt ein FTP-Wert" is a dead end for
// someone who does not know what FTP is; "ride 20 minutes as hard as you can
// hold, then upload as usual" is something a person can act on this weekend.
// Nothing here asks them to start a test mode or press anything during the
// ride — the normal upload is the whole protocol.
type Gap struct {
	// Key lets the frontend order and style gaps without parsing German.
	Key string `json:"key"`
	// Unlocks names what the rider gets out of closing it, in their words.
	Unlocks     string `json:"unlocks"`
	Instruction string `json:"instruction"`
}

const (
	GapThreshold = "threshold"
	GapWeight    = "weight"
	GapPerson    = "person"
	GapClimb     = "climb"
	GapSensors   = "sensors"
	GapMaxEffort = "max_effort"
)

// DataGaps reports what is missing, cheapest to close first: entering a number
// beats riding for it, and riding for it beats buying a sensor.
//
// Silent about anything already covered — a list that keeps nagging about
// things you have done is a list people stop reading.
func DataGaps(ctx context.Context, pool *pgxpool.Pool, userID int64, estimates Estimates) ([]Gap, error) {
	facts, err := loadGapFacts(ctx, pool, userID)
	if err != nil {
		return nil, err
	}

	var gaps []Gap
	for _, gap := range []func(gapFacts, Estimates) (Gap, bool){
		weightGap, personGap, thresholdGap, maxEffortGap, climbGap, sensorsGap,
	} {
		if g, ok := gap(facts, estimates); ok {
			gaps = append(gaps, g)
		}
	}
	return gaps, nil
}

// gapFacts is what the rider's profile and recent rides say about the missing data.
type gapFacts struct {
	ftp, lthr, birthYear *int
	weight               *float64
	sex                  *string
	hasPower             bool
	hasHR                bool
	longestGain          *float64
	// Outside and on a trainer in the last eight weeks (#1959): a rider
	// who has only been on the trainer gets no climb to ride and the
	// threshold test as a trainer session.
	recentOutdoor, recentIndoor bool
	observedMax                 *ObservedMaxHR
}

func (f gapFacts) trainerOnly() bool { return f.recentIndoor && !f.recentOutdoor }

func loadGapFacts(ctx context.Context, pool *pgxpool.Pool, userID int64) (gapFacts, error) {
	var f gapFacts
	if err := pool.QueryRow(ctx,
		`SELECT ftp_watts, lthr_bpm, weight_kg, birth_year, sex FROM users WHERE id = $1`, userID,
	).Scan(&f.ftp, &f.lthr, &f.weight, &f.birthYear, &f.sex); err != nil {
		return gapFacts{}, err
	}

	// One pass over the recent rides answers all three data questions.
	// bool_or over no rows is NULL, not false — without the coalesce a rider
	// who has not uploaded anything yet gets an error instead of their list of
	// gaps, which is exactly the moment the list matters most.
	if err := pool.QueryRow(ctx, `
		SELECT
			coalesce(bool_or(normalized_power_watts IS NOT NULL), false),
			coalesce(bool_or(avg_heart_rate IS NOT NULL), false),
			max(elevation_gain_meters),
			coalesce(bool_or(NOT indoor AND started_at > now() - interval '56 days'), false),
			coalesce(bool_or(indoor AND started_at > now() - interval '56 days'), false)
		FROM activities
		WHERE user_id = $1 AND started_at > now() - make_interval(days => $2)`,
		userID, estimateHistoryDays,
	).Scan(&f.hasPower, &f.hasHR, &f.longestGain, &f.recentOutdoor, &f.recentIndoor); err != nil {
		return gapFacts{}, err
	}

	observedMax, err := ObservedMax(ctx, pool, userID)
	if err != nil {
		return gapFacts{}, err
	}
	f.observedMax = observedMax
	return f, nil
}

// Cheapest first: a number typed into a form, no riding required. On a
// trainer there is no hill to turn into watts, but the pulse's calories
// need the weight just the same.
func weightGap(f gapFacts, _ Estimates) (Gap, bool) {
	if f.weight != nil {
		return Gap{}, false
	}
	if !f.trainerOnly() {
		return Gap{
			Key:     GapWeight,
			Unlocks: "Wie viel Kraft du am Berg trittst — in Watt, ohne Leistungsmesser.",
			Instruction: "Trag dein Körpergewicht oben ein. Mehr braucht es nicht: aus deinem Tempo " +
				"am Anstieg und deinem Gewicht lässt sich überschlagen, wie viel du getreten hast.",
		}, true
	}
	if !f.hasHR {
		return Gap{}, false
	}
	return Gap{
		Key:     GapWeight,
		Unlocks: "Wie viele Kalorien eine Fahrt gekostet hat.",
		Instruction: "Trag dein Körpergewicht oben ein. Der Energieverbrauch aus dem Puls hängt " +
			"daran — ohne es sagt die App lieber nichts als zu raten.",
	}, true
}

// Also a form field, and only worth mentioning to someone who records a
// pulse — without one the estimate could not be computed anyway.
func personGap(f gapFacts, _ Estimates) (Gap, bool) {
	if !f.hasHR || (f.birthYear != nil && f.sex != nil) {
		return Gap{}, false
	}
	return Gap{
		Key:     GapPerson,
		Unlocks: "Wie viele Kalorien eine Fahrt gekostet hat.",
		Instruction: "Trag oben dein Geburtsjahr ein und wähle, mit welcher der beiden Varianten " +
			"der Formel gerechnet werden soll. Der Energieverbrauch aus dem Puls hängt außer am " +
			"Puls selbst am Körpergewicht, am Alter und am Geschlecht — ohne diese Angaben bleibt " +
			"nur Raten, und dann sagt die App lieber nichts.",
	}, true
}

// The threshold until one is entered (#1959): an estimate from the rides
// (or the zones' stand-in) carries the load meanwhile, so the gap says what
// a real one would sharpen instead of disappearing.
func thresholdGap(f gapFacts, estimates Estimates) (Gap, bool) {
	if f.ftp != nil || f.lthr != nil {
		return Gap{}, false
	}
	unlocks := "Wie hart eine Fahrt für dich war, und damit deine Trainingsbelastung, " +
		"Fitness und Form."
	if estimates.FTPWatts != nil || estimates.LTHRBpm != nil {
		unlocks = "Genauere Zonen und Belastung: bis dahin rechnet die App mit einer Schätzung aus " +
			"deinen Fahrten, die du oben auch übernehmen kannst."
	}
	instruction := "Such dir eine Strecke, auf der du 20 Minuten am Stück fahren kannst, ohne " +
		"anhalten zu müssen — leicht ansteigend ist ideal, weil dein Tempo dann von allein " +
		"gleichmäßig bleibt. Fahr so schnell, wie du es gerade noch 20 Minuten durchhältst: " +
		"am Ende soll es richtig wehtun, aber du sollst nicht schon vorher einbrechen. Danach " +
		"lädst du die Fahrt hoch wie immer."
	if f.trainerOnly() {
		instruction = "Das geht auch auf dem Trainer: fahr dich 10 Minuten locker ein, dann 20 Minuten " +
			"so hart, wie du es gerade noch gleichmäßig durchhältst — gleicher Gang, gleicher " +
			"Widerstand, die Trittfrequenz halten. Am Ende soll es richtig wehtun, aber du sollst " +
			"nicht schon vorher einbrechen. Danach lädst du die Fahrt hoch wie immer."
	}
	return Gap{Key: GapThreshold, Unlocks: unlocks, Instruction: instruction}, true
}

// Pulsbereiche ganz ohne Schwellentest (#624): der bisher härteste
// aufgezeichnete Puls kann einspringen — aber nur, wenn er ehrlich nach
// einer Ausbelastung aussieht. Sonst lieber sagen, warum nicht, statt aus
// einem ruhigen Tag stille Zonen zu bauen.
func maxEffortGap(f gapFacts, estimates Estimates) (Gap, bool) {
	if f.lthr != nil || estimates.LTHRBpm != nil || f.observedMax == nil || f.observedMax.plausible(f.birthYear) {
		return Gap{}, false
	}
	return Gap{
		Key:     GapMaxEffort,
		Unlocks: "Pulsbereiche, auch ganz ohne eigenen Schwellentest.",
		Instruction: fmt.Sprintf(
			"Dein bisher höchster aufgezeichneter Puls (%d) sieht nicht nach einer echten "+
				"Ausbelastung aus — dafür warst du noch nie hart genug unterwegs. Bau einmal ein "+
				"paar ganz kurze, maximale Antritte ein: aus dem Sattel 15 bis 20 Sekunden lang "+
				"sprinten, zwei- bis dreimal mit ein paar Minuten Pause dazwischen. Danach lädst du "+
				"die Fahrt hoch wie immer.",
			f.observedMax.Bpm),
	}, true
}

// A climb worth the name is what VAM needs; the thresholds are the ones
// bestClimb uses, so the instruction and the analysis agree. Not to a rider
// who is on the trainer for the winter: there is no hill to send them to.
func climbGap(f gapFacts, _ Estimates) (Gap, bool) {
	needsClimb := !f.trainerOnly() && (f.longestGain == nil || *f.longestGain < minClimbGainMeters)
	if !needsClimb {
		return Gap{}, false
	}
	return Gap{
		Key:     GapClimb,
		Unlocks: "Deine Kletterrate — die einzige harte Leistungszahl, die ganz ohne Messgerät geht.",
		Instruction: "Nimm einmal eine Strecke mit einem längeren Anstieg mit: mindestens einen " +
			"halben Kilometer am Stück bergauf und rund 30 Höhenmeter. Wie schnell du hochkommst, " +
			"ist über Monate hinweg vergleichbar — anders als dein Schnitt in der Ebene.",
	}, true
}

// Last, because it is the only one that costs money — and it is phrased as
// information, not as a purchase recommendation.
func sensorsGap(f gapFacts, _ Estimates) (Gap, bool) {
	if f.hasPower || f.hasHR {
		return Gap{}, false
	}
	return Gap{
		Key:     GapSensors,
		Unlocks: "Eine Einordnung, wie anstrengend eine Fahrt war, statt nur wie schnell.",
		Instruction: "Deine Fahrten enthalten bisher weder Puls noch Leistung. Mit einem Pulsgurt " +
			"oder einer Uhr, die den Puls aufzeichnet, kann die App Anstrengung und Erholung " +
			"beurteilen. Ohne geht vieles trotzdem — Tempo, Höhenprofil und Wind wertet sie so " +
			"oder so aus.",
	}, true
}
