package analyze

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Zone struct {
	Key     string  `json:"key"`
	Name    string  `json:"name"`
	Meaning string  `json:"meaning"`
	Seconds int     `json:"seconds"`
	Share   float64 `json:"share"`
}

type ZoneDistribution struct {
	Zones        []Zone      `json:"zones"`
	TotalSeconds int         `json:"total_seconds"`
	Statements   []Statement `json:"statements"`
	// Assumed: built on an observed maximum pulse, not a threshold the rider confirmed.
	Assumed bool `json:"assumed,omitempty"`
}

// zoneDefs are Friel's bands by lower edge in % of LTHR, ascending; the last one is open-ended.
var zoneDefs = []struct {
	key, name, meaning string
	minPctLTHR         float64
}{
	{"recovery", "Ganz locker", "Erholung. Hier passiert kein Trainingsreiz — und genau das ist der Zweck: du könntest mühelos nebenher reden.", 0},
	{"endurance", "Grundlage", "Der Bereich, in dem Ausdauer wächst. Du kannst in ganzen Sätzen reden und stundenlang so weiterfahren.", 81},
	{"tempo", "Zügig", "Fühlt sich nach Training an und ist doch der teuerste Kompromiss: zu hart, um sich zu erholen, zu leicht für einen echten Reiz.", 90},
	{"threshold", "Schwelle", "Knapp an der Grenze, die du etwa eine Stunde halten kannst. Reden geht nur noch in Wortfetzen.", 94},
	{"vo2", "Ganz hart", "Über deiner Schwelle. Nur in kurzen Intervallen haltbar, und danach brauchst du echte Erholung.", 100},
}

// zoneForRatio uses the chart's own table, so a ride the chart calls "Grundlage" can't be titled hard.
func zoneForRatio(ratio float64) int {
	band := 0
	for i, z := range zoneDefs {
		if ratio >= z.minPctLTHR/100 {
			band = i
		}
	}
	return band
}

// aerobicMaxRatioHR tops the endurance band; above efficiencyMaxIF as resting pulse is ~40 % of threshold.
var aerobicMaxRatioHR = zoneDefs[2].minPctLTHR / 100

const (
	// greyZoneMaxShare: polarised training keeps the tempo band near a fifth; a quarter is worth a word.
	greyZoneMaxShare = 0.25
	// hardMinShare: under it nothing in the week was hard enough to be a stimulus.
	hardMinShare = 0.02
	// easyTargetShare is the "80" in 80/20.
	easyTargetShare = 0.80
	// zoneVerdictMinSeconds: with less pulse a week, one ride decides the whole distribution.
	zoneVerdictMinSeconds = 3 * 3600
	// zoneRideMinSeconds: under ten minutes of pulse a ride has no distribution worth showing.
	zoneRideMinSeconds = 600
	// zoneMixedHardShare: above it a ride is an interval session, whatever its biggest band says.
	zoneMixedHardShare = 0.15
)

// ZoneBounds are the lower edges of zones 2..n in bpm: width_bucket puts everything below into zone 1.
func ZoneBounds(lthrBpm int) []float64 {
	bounds := make([]float64, 0, len(zoneDefs)-1)
	for _, z := range zoneDefs[1:] {
		bounds = append(bounds, float64(lthrBpm)*z.minPctLTHR/100)
	}
	return bounds
}

func distribution(seconds []int) ZoneDistribution {
	out := ZoneDistribution{Zones: make([]Zone, len(zoneDefs))}
	for i, def := range zoneDefs {
		out.Zones[i] = Zone{Key: def.key, Name: def.name, Meaning: def.meaning}
		if i < len(seconds) {
			out.Zones[i].Seconds = seconds[i]
			out.TotalSeconds += seconds[i]
		}
	}
	if out.TotalSeconds > 0 {
		for i := range out.Zones {
			out.Zones[i].Share = float64(out.Zones[i].Seconds) / float64(out.TotalSeconds)
		}
	}
	return out
}

// shares collapses the bands into the three a training distribution is judged on.
func (d ZoneDistribution) shares() (easy, grey, hard float64) {
	for _, z := range d.Zones {
		switch z.Key {
		case "recovery", "endurance":
			easy += z.Share
		case "tempo":
			grey += z.Share
		default:
			hard += z.Share
		}
	}
	return easy, grey, hard
}

// RideZones names the band the ride mostly lived in; false under zoneRideMinSeconds of pulse.
func RideZones(seconds []int) (ZoneDistribution, bool) {
	d := distribution(seconds)
	if d.TotalSeconds < zoneRideMinSeconds {
		return ZoneDistribution{}, false
	}

	var top Zone
	for _, z := range d.Zones {
		if z.Seconds > top.Seconds {
			top = z
		}
	}

	// An interval ride mostly recovers, so its biggest band would contradict the card calling it hard.
	if easy, grey, hard := d.shares(); hard >= zoneMixedHardShare {
		return ZoneDistribution{
			Zones:        d.Zones,
			TotalSeconds: d.TotalSeconds,
			Statements: []Statement{{
				Text: fmt.Sprintf(
					"Diese Fahrt hatte kein einheitliches Tempo: %d %% locker, %d %% zügig, %d %% hart. "+
						"So sieht es aus, wenn du zwischendurch richtig Gas gegeben hast — der "+
						"Durchschnittspuls verrät davon nichts, die Aufteilung schon.",
					int(easy*100+0.5), int(grey*100+0.5), int(hard*100+0.5)),
				Metric:  fmt.Sprintf("%s Puls aufgezeichnet", duration(d.TotalSeconds)),
				Metrics: []Stat{durationStat(d.TotalSeconds, "Puls aufgezeichnet")},
				Kind:    "zones",
			}},
		}, true
	}

	d.Statements = []Statement{{
		Text: fmt.Sprintf("Den größten Teil der Fahrt lag dein Puls im Bereich „%s\". %s",
			top.Name, top.Meaning),
		Metric: fmt.Sprintf("%s davon · %s Puls aufgezeichnet",
			duration(top.Seconds), duration(d.TotalSeconds)),
		Metrics: []Stat{
			durationStat(top.Seconds, top.Name),
			durationStat(d.TotalSeconds, "Insgesamt aufgezeichnet"),
		},
		Kind: "zones",
	}}
	return d, true
}

// WeeklyZones judges a block of weeks: one grey-zone ride is a ride, a month of them a pattern.
func WeeklyZones(seconds []int) ZoneDistribution {
	d := distribution(seconds)
	if d.TotalSeconds < zoneVerdictMinSeconds {
		if d.TotalSeconds > 0 {
			d.Statements = []Statement{{
				Kind: "hint_history",
				Text: fmt.Sprintf(
					"Für eine Aussage über deine Verteilung ist noch zu wenig Puls aufgezeichnet — "+
						"bisher %s in den letzten Wochen, sinnvoll wird es ab etwa drei Stunden.",
					duration(d.TotalSeconds)),
			}}
		}
		return d
	}

	easy, grey, hard := d.shares()
	d.Statements = []Statement{{
		Text: weeklyZonesAdvice(easy, grey, hard),
		Metric: fmt.Sprintf("%d %% locker · %d %% zügig · %d %% hart · %s Puls aufgezeichnet",
			int(easy*100+0.5), int(grey*100+0.5), int(hard*100+0.5), duration(d.TotalSeconds)),
		Kind: "zones",
	}}
	return d
}

// weeklyZonesAdvice names the one change the split of easy, grey and hard shares asks for, if any.
func weeklyZonesAdvice(easy, grey, hard float64) string {
	switch {
	case grey > greyZoneMaxShare:
		return fmt.Sprintf(
			"%d %% deiner Zeit lagen im zügigen Bereich. Das ist der teuerste Kompromiss: zu hart, "+
				"um sich davon zu erholen, zu leicht für einen echten Reiz. Fahr die lockeren Fahrten "+
				"deutlich lockerer — und wenn es hart sein soll, dann richtig.",
			int(grey*100+0.5))
	case hard < hardMinShare:
		return fmt.Sprintf(
			"Du fährst fast alles ruhig (%d %% locker). Das ist eine gute Grundlage, aber ohne eine "+
				"harte Einheit fehlt der Reiz nach oben. Eine Fahrt pro Woche mit ein paar kurzen, "+
				"kräftigen Anstiegen reicht schon.",
			int(easy*100+0.5))
	case easy >= easyTargetShare:
		return fmt.Sprintf(
			"Deine Verteilung passt: %d %% locker, %d %% hart, wenig dazwischen. Genau so ist "+
				"Training am wirksamsten — der Großteil ruhig, ein kleiner Teil richtig hart.",
			int(easy*100+0.5), int(hard*100+0.5))
	default:
		return fmt.Sprintf(
			"Du fährst %d %% locker und %d %% hart. Etwas mehr Ruhe in den lockeren Fahrten würde "+
				"die harten besser wirken lassen — angepeilt sind rund 80 %% locker.",
			int(easy*100+0.5), int(hard*100+0.5))
	}
}

// zoneSeconds sums in the database: five numbers instead of a week's hundreds of thousands of samples.
func zoneSeconds(ctx context.Context, pool *pgxpool.Pool, activityIDs []int64, lthrBpm int) ([]int, error) {
	seconds := make([]int, len(zoneDefs))
	if len(activityIDs) == 0 || lthrBpm <= 0 {
		return seconds, nil
	}

	rows, err := pool.Query(ctx, `
		SELECT bucket, sum(gap)::bigint FROM (
			SELECT width_bucket(heart_rate::float, $2::float[]) AS bucket,
			       extract(epoch FROM time - lag(time) OVER (PARTITION BY activity_id ORDER BY time)) AS gap
			FROM samples
			WHERE activity_id = ANY($1) AND heart_rate IS NOT NULL
		) t
		-- A stop belongs to no zone.
		WHERE gap > 0 AND gap <= $3
		GROUP BY bucket`,
		activityIDs, ZoneBounds(lthrBpm), MaxSampleGapSeconds,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var bucket, total int
		if err := rows.Scan(&bucket, &total); err != nil {
			return nil, err
		}
		if bucket >= 0 && bucket < len(seconds) {
			seconds[bucket] = total
		}
	}
	return seconds, rows.Err()
}

// zoneSecondsPerActivity is zoneSeconds split per ride, for list rows.
func zoneSecondsPerActivity(ctx context.Context, pool *pgxpool.Pool, activityIDs []int64, lthrBpm int) (map[int64][]int, error) {
	out := map[int64][]int{}
	if len(activityIDs) == 0 || lthrBpm <= 0 {
		return out, nil
	}

	rows, err := pool.Query(ctx, `
		SELECT activity_id, bucket, sum(gap)::bigint FROM (
			SELECT activity_id, width_bucket(heart_rate::float, $2::float[]) AS bucket,
			       extract(epoch FROM time - lag(time) OVER (PARTITION BY activity_id ORDER BY time)) AS gap
			FROM samples
			WHERE activity_id = ANY($1) AND heart_rate IS NOT NULL
		) t
		WHERE gap > 0 AND gap <= $3
		GROUP BY activity_id, bucket`,
		activityIDs, ZoneBounds(lthrBpm), MaxSampleGapSeconds,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var activityID int64
		var bucket, total int
		if err := rows.Scan(&activityID, &bucket, &total); err != nil {
			return nil, err
		}
		seconds := out[activityID]
		if seconds == nil {
			seconds = make([]int, len(zoneDefs))
		}
		if bucket >= 0 && bucket < len(seconds) {
			seconds[bucket] = total
		}
		out[activityID] = seconds
	}
	return out, rows.Err()
}

// ZoneShare is just enough for a list row to paint its bar.
type ZoneShare struct {
	Key   string  `json:"key"`
	Share float64 `json:"share"`
}

// ZoneShares is the lightweight per-ride view for list endpoints.
type ZoneShares struct {
	Zones []ZoneShare `json:"zones"`
	// Assumed means the same as ZoneDistribution.Assumed.
	Assumed bool `json:"assumed,omitempty"`
}

// Distribution has the shares only; the seconds behind them are not in the list view.
func (s ZoneShares) Distribution() *ZoneDistribution {
	zones := make([]Zone, len(s.Zones))
	for i, z := range s.Zones {
		zones[i] = Zone{Key: z.Key, Share: z.Share}
	}
	return &ZoneDistribution{Zones: zones, Assumed: s.Assumed}
}

// ActivityZoneShares leaves out rides with too little pulse, like RideZones: no bar beats a wrong one.
func ActivityZoneShares(ctx context.Context, pool *pgxpool.Pool, activityIDs []int64, lthrBpm *int, assumed bool) (map[int64]ZoneShares, error) {
	if lthrBpm == nil || len(activityIDs) == 0 {
		return nil, nil
	}
	secondsByActivity, err := zoneSecondsPerActivity(ctx, pool, activityIDs, *lthrBpm)
	if err != nil {
		return nil, err
	}

	out := map[int64]ZoneShares{}
	for id, seconds := range secondsByActivity {
		d := distribution(seconds)
		if d.TotalSeconds < zoneRideMinSeconds {
			continue
		}
		zones := make([]ZoneShare, len(d.Zones))
		for i, z := range d.Zones {
			zones[i] = ZoneShare{Key: z.Key, Share: z.Share}
		}
		out[id] = ZoneShares{Zones: zones, Assumed: assumed}
	}
	return out, nil
}

// ActivityZones is nil without a threshold; assumed marks one resolved from the max pulse by EffectiveLTHR.
func ActivityZones(ctx context.Context, pool *pgxpool.Pool, activityID int64, lthrBpm *int, assumed bool) (*ZoneDistribution, error) {
	if lthrBpm == nil {
		return nil, nil
	}
	seconds, err := zoneSeconds(ctx, pool, []int64{activityID}, *lthrBpm)
	if err != nil {
		return nil, err
	}
	d, ok := RideZones(seconds)
	if !ok {
		return nil, nil
	}
	d.Assumed = assumed
	return &d, nil
}

// RecentZones judges the last zoneWeeks; assumed marks a threshold resolved from the max pulse.
func RecentZones(ctx context.Context, pool *pgxpool.Pool, userID int64, lthrBpm *int, assumed bool) (ZoneDistribution, error) {
	if lthrBpm == nil {
		// Without a threshold, point to the profile, which usually has an estimate from the rider's rides.
		return ZoneDistribution{Statements: []Statement{{
			Kind: "hint_profile",
			Text: "Für Pulsbereiche fehlt dein Schwellenpuls. Ohne ihn lässt sich nicht sagen, was für " +
				"dich locker und was hart ist. Im Profil steht meist schon eine Schätzung aus deinen " +
				"eigenen Fahrten bereit.",
		}}}, nil
	}

	rows, err := pool.Query(ctx, `
		SELECT id FROM activities
		WHERE user_id = $1 AND started_at > now() - make_interval(weeks => $2)`,
		userID, zoneWeeks,
	)
	if err != nil {
		return ZoneDistribution{}, err
	}
	defer rows.Close()

	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return ZoneDistribution{}, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return ZoneDistribution{}, err
	}

	seconds, err := zoneSeconds(ctx, pool, ids, *lthrBpm)
	if err != nil {
		return ZoneDistribution{}, err
	}
	d := WeeklyZones(seconds)
	d.Assumed = assumed
	return d, nil
}

// zoneWeeks: long enough to be a pattern, short enough to describe how the rider trains now.
const zoneWeeks = 4
