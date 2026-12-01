package analyze

import "fmt"

// Insight is rule-based advice: Action says what to do and Reason why, so a rider can trust it.
type Insight struct {
	// Action is empty when the data supports no advice yet.
	Action   string `json:"action"`
	Reason   string `json:"reason"`
	Severity string `json:"severity"` // "info" | "success" | "warning"
}

// minHistoryDaysForInsights counts calendar days since the first ride: a first day of uploads is one day.
const minHistoryDaysForInsights = 7

// freshTooLongDays: rested helps before a hard day but harms as a state; say so once it clearly lasted.
const freshTooLongDays = 10

// Insights only says why to wait on short history: advice from four days would be confident and wrong.
func Insights(series []DayLoad) []Insight {
	if len(series) < minHistoryDaysForInsights {
		return []Insight{{
			Severity: "info",
			Reason: fmt.Sprintf(
				"Für einen Rat zu deinem Training ist deine Historie noch zu kurz (%d von %d Tagen seit "+
					"der ersten Fahrt). Fahr einfach weiter wie bisher — sobald genug zusammengekommen ist, "+
					"wird es hier konkret.",
				len(series), minHistoryDaysForInsights),
		}}
	}

	latest := series[len(series)-1]
	// Seven days before the latest entry, not len-7 (six days): the text says "in einer Woche".
	weekAgo := series[max(0, len(series)-1-7)]

	var insights []Insight
	if latest.TSB < -30 {
		insights = append(insights, overreachedInsight(latest.TSB))
	}
	if latest.TSB > 15 && latest.CTL >= weekAgo.CTL {
		insights = append(insights, readyForAHardDayInsight())
	}
	if fresh := freshFor(series); fresh >= freshTooLongDays {
		insights = append(insights, restedTooLongInsight(fresh))
	}
	if weekAgo.CTL > 0 {
		if drop := (weekAgo.CTL - latest.CTL) / weekAgo.CTL; drop > 0.10 {
			insights = append(insights, fitnessDroppingInsight(drop))
		}
	}
	if len(insights) == 0 {
		insights = append(insights, balancedLoadInsight())
	}
	return insights
}

func overreachedInsight(tsb float64) Insight {
	return Insight{
		Severity: "warning",
		Action: "Nimm dir die nächsten zwei bis drei Tage bewusst locker: kurze Runden im Tempo, " +
			"in dem du dich noch unterhalten könntest — oder gar nicht fahren.",
		Reason: fmt.Sprintf(
			"Deine Belastung der letzten Tage liegt weit über dem, was du gewohnt bist (Frische %s). "+
				"Fitness entsteht in der Erholung nach dem Reiz, nicht im Reiz selbst — ohne diese Tage "+
				"wird daraus keine Form, sondern Erschöpfung.", signed(tsb)),
	}
}

func readyForAHardDayInsight() Insight {
	return Insight{
		Severity: "success",
		Action: "Wenn du etwas Anspruchsvolles vorhast — eine lange Tour, deinen Hausberg, einen " +
			"Wettkampf — dann in den nächsten Tagen.",
		Reason: "Du bist erholt und deine Fitness ist zuletzt nicht gefallen. Besser wird die " +
			"Ausgangslage für einen harten Tag nicht.",
	}
}

func restedTooLongInsight(freshDays int) Insight {
	return Insight{
		Severity: "info",
		Action:   "Fahr wieder regelmäßiger — lieber dreimal kurz in der Woche als einmal lang.",
		Reason: fmt.Sprintf(
			"Du bist seit %d Tagen durchgehend gut erholt. Das klingt gut, heißt aber auch: du "+
				"trainierst gerade zu wenig, um deine Fitness zu halten.", freshDays),
	}
}

func fitnessDroppingInsight(drop float64) Insight {
	return Insight{
		Severity: "warning",
		Action: "Setz dir für die nächsten zwei Wochen zwei bis drei feste Termine, an denen du " +
			"fährst — auch wenn es nur eine Stunde ist.",
		Reason: fmt.Sprintf(
			"Dein Trainingsumfang ist in einer Woche um %d %% gesunken. Fitness fällt langsamer, "+
				"als sie steigt, aber sie fällt — regelmäßig kurz zu fahren hält mehr davon als eine "+
				"einzelne lange Ausfahrt.", int(drop*100+0.5)),
	}
}

func balancedLoadInsight() Insight {
	return Insight{
		Severity: "info",
		Action: "Wenn du aufbauen willst, mach eine Fahrt pro Woche 15 bis 20 Minuten länger — " +
			"nicht härter, nur länger.",
		Reason: "Belastung und Erholung halten sich bei dir gerade die Waage. Das ist ein gesunder " +
			"Zustand, aber ohne einen etwas größeren Reiz bleibt die Fitness, wo sie ist.",
	}
}

// freshFor counts the clearly rested days up to the latest; one rest day says nothing, a fortnight does.
func freshFor(series []DayLoad) int {
	days := 0
	for i := len(series) - 1; i >= 0; i-- {
		if series[i].TSB <= 15 {
			break
		}
		days++
	}
	return days
}
