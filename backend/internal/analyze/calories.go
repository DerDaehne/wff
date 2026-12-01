package analyze

import "fmt"

// Sex values as stored: the formula has two coefficient sets; anything else means no calorie estimate.
const (
	SexMale   = "male"
	SexFemale = "female"
)

const (
	// caloriesMinHeartRate: below it the regression leaves its fitted range and turns negative.
	caloriesMinHeartRate = 90
	kjPerKcal            = 4.184
)

// Calories estimates a ride's kcal by Keytel et al. (2005); false when an input is missing or out of range.
func Calories(avgHeartRateBpm float64, seconds int, weightKg float64, age int, sex string) (int, bool) {
	if avgHeartRateBpm < caloriesMinHeartRate || seconds <= 0 || weightKg <= 0 || age <= 0 {
		return 0, false
	}

	var kjPerMinute float64
	switch sex {
	case SexMale:
		kjPerMinute = -55.0969 + 0.6309*avgHeartRateBpm + 0.1988*weightKg + 0.2017*float64(age)
	case SexFemale:
		kjPerMinute = -20.4022 + 0.4472*avgHeartRateBpm - 0.1263*weightKg + 0.0740*float64(age)
	default:
		return 0, false
	}
	if kjPerMinute <= 0 {
		return 0, false
	}

	kcal := kjPerMinute / kjPerKcal * (float64(seconds) / 60)
	return int(kcal + 0.5), true
}

// calories uses the average pulse, exact for this linear formula, over moving time: stops burn nothing.
func (f RideFacts) calories() (kcal, age int, ok bool) {
	age, ok = f.ageAtRide()
	if !ok || f.AvgHeartRate == nil || f.WeightKg == nil || f.Sex == nil {
		return 0, 0, false
	}
	kcal, ok = Calories(*f.AvgHeartRate, f.MovingSeconds, *f.WeightKg, age, *f.Sex)
	return kcal, age, ok
}

// caloriesStatement calls the figure an estimate: riders plan their eating around it.
func caloriesStatement(kcal int, age int) Statement {
	return Statement{
		Text: fmt.Sprintf("Diese Fahrt hat dich etwa %d Kilokalorien gekostet. Das ist eine "+
			"Schätzung aus deinem Puls, nicht eine Messung — je nach Tagesform liegt der "+
			"echte Wert gut ein Fünftel darüber oder darunter.", kcal),
		Metric:  fmt.Sprintf("aus Puls, Gewicht und Alter (%d) · Formel nach Keytel", age),
		Metrics: []Stat{{Value: fmt.Sprintf("%d", kcal), Unit: "kcal"}},
		Kind:    "calories",
	}
}
