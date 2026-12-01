// Package fitparse decodes .fit activity files (via muktihari/fit) into
// internal structs that map 1:1 onto the activities/samples schema
// (see arch-wff-datenmodell). No DB or HTTP concerns here.
package fitparse

import (
	"bytes"
	"errors"
	"time"

	"github.com/muktihari/fit/decoder"
	"github.com/muktihari/fit/profile/basetype"
	"github.com/muktihari/fit/profile/filedef"
	"github.com/muktihari/fit/profile/mesgdef"
	"github.com/muktihari/fit/profile/typedef"
)

var (
	ErrNotFITFile = errors.New("not a FIT file")
	ErrCorrupted  = errors.New("corrupted FIT file (checksum mismatch)")
	ErrNoActivity = errors.New("FIT file does not contain a complete activity")
)

// FileID identifies the recording device+session, used by the persistence
// layer to derive a dedup key (see ticket "Persistenz: Activity+Samples-Insert").
type FileID struct {
	SerialNumber uint32
	TimeCreated  time.Time
}

type Activity struct {
	FileID FileID

	Sport string
	// SubSport is the device's own word for the kind of ride ("indoor_cycling",
	// "road"), empty when it wrote none.
	SubSport string
	// Indoor is a ride on a trainer (#1954): the device said so (SubSport), or
	// it recorded neither a position nor a distance. Such a ride counts by
	// time, heart rate and load, never by km or speed.
	Indoor         bool
	StartedAt      time.Time
	ElapsedSeconds int
	MovingSeconds  int

	DistanceMeters      *float64
	ElevationGainMeters *float64

	AvgPowerWatts        *float64
	MaxPowerWatts        *float64
	NormalizedPowerWatts *float64
	AvgHeartRate         *float64
	MaxHeartRate         *float64
	AvgCadence           *float64
	MaxCadence           *float64
	IntensityFactor      *float64
	TrainingStressScore  *float64

	TotalDescentMeters    *float64
	AvgGradePercent       *float64
	AvgPosGradePercent    *float64
	AvgNegGradePercent    *float64
	MaxPosGradePercent    *float64
	MaxNegGradePercent    *float64
	ThresholdPowerWatts   *float64
	TotalCaloriesKcal     *float64
	MetabolicCaloriesKcal *float64
	// AvgLeftRightBalance, like Sample.LeftRightBalance, is a bitfield — percent
	// + a right-leg flag, not a guessed side (see Sample for why).
	AvgLeftRightBalancePercent         *float64
	AvgLeftRightBalanceRightLeg        *bool
	AvgLeftTorqueEffectivenessPercent  *float64
	AvgRightTorqueEffectivenessPercent *float64
	AvgLeftPedalSmoothnessPercent      *float64
	AvgRightPedalSmoothnessPercent     *float64
	AvgCombinedPedalSmoothnessPercent  *float64

	Samples []Sample
	Laps    []Lap
}

// Lap is a device-side round/interval marker (manual button press or
// auto-lap), not something we derive ourselves — see arch-wff-ingestion.
type Lap struct {
	StartedAt      time.Time
	ElapsedSeconds int

	DistanceMeters *float64
	AvgPowerWatts  *float64
	MaxPowerWatts  *float64
	AvgHeartRate   *float64
	MaxHeartRate   *float64
	AvgSpeedMps    *float64
	MaxSpeedMps    *float64
}

type Sample struct {
	Time time.Time

	Lat, Lon           *float64
	AltitudeMeters     *float64
	PowerWatts         *int
	HeartRate          *int
	Cadence            *int
	SpeedMps           *float64
	TemperatureCelsius *float64

	GradePercent *float64
	CaloriesKcal *int
	// LeftRightBalance is a bitfield in the FIT spec, not a plain percentage:
	// the low 7 bits are a contribution percent, the top bit says whether that
	// percent describes the right leg or an unspecified side. Kept as the two
	// underlying facts instead of guessing a side when the bit is unset.
	LeftRightBalancePercent         *float64
	LeftRightBalanceRightLeg        *bool
	LeftTorqueEffectivenessPercent  *float64
	RightTorqueEffectivenessPercent *float64
	LeftPedalSmoothnessPercent      *float64
	RightPedalSmoothnessPercent     *float64
	CombinedPedalSmoothnessPercent  *float64
	GpsAccuracyMeters               *int
	Resistance                      *int
}

// Parse decodes raw .fit bytes into an Activity. Corrupt, empty, or non-FIT
// input never panics — it always comes back as one of the sentinel errors
// above (checkable via errors.Is).
func Parse(data []byte) (act *Activity, err error) {
	defer func() {
		if r := recover(); r != nil {
			act, err = nil, ErrNotFITFile
		}
	}()

	fileActivity, err := decodeActivity(data)
	if err != nil {
		return nil, err
	}
	session := fileActivity.Sessions[0]
	a := sessionSummary(fileActivity.FileId, session)
	a.Samples = samplesFrom(fileActivity.Records)
	if session.SubSport != typedef.SubSportInvalid {
		a.SubSport = session.SubSport.String()
	}
	a.markIndoor(session.SubSport)
	a.Laps = lapsFrom(fileActivity.Laps)
	return a, nil
}

// decodeActivity returns the decoded activity file, which has at least one session with an elapsed time.
func decodeActivity(data []byte) (*filedef.Activity, error) {
	lis := filedef.NewListener()
	defer lis.Close()

	dec := decoder.New(bytes.NewReader(data), decoder.WithMesgListener(lis))
	if _, decErr := dec.Decode(); decErr != nil {
		switch {
		case errors.Is(decErr, decoder.ErrCRCChecksumMismatch):
			return nil, ErrCorrupted
		default:
			return nil, ErrNotFITFile
		}
	}

	f := lis.File()
	fileActivity, ok := f.(*filedef.Activity)
	if !ok || len(fileActivity.Sessions) == 0 {
		return nil, ErrNoActivity
	}
	if fileActivity.Sessions[0].TotalElapsedTime == basetype.Uint32Invalid {
		return nil, ErrNoActivity
	}
	return fileActivity, nil
}

func sessionSummary(fileID mesgdef.FileId, session *mesgdef.Session) *Activity {
	a := &Activity{
		FileID: FileID{
			SerialNumber: fileID.SerialNumber,
			TimeCreated:  fileID.TimeCreated,
		},
		Sport:          session.Sport.String(),
		StartedAt:      session.StartTime,
		ElapsedSeconds: int(session.TotalElapsedTimeScaled()),
		MovingSeconds:  int(session.TotalTimerTimeScaled()),

		DistanceMeters:       scaledUint32OrNil(session.TotalDistance, session.TotalDistanceScaled()),
		ElevationGainMeters:  uint16OrNil(session.TotalAscent),
		AvgPowerWatts:        uint16OrNil(session.AvgPower),
		MaxPowerWatts:        uint16OrNil(session.MaxPower),
		NormalizedPowerWatts: uint16OrNil(session.NormalizedPower),
		AvgHeartRate:         uint8OrNil(session.AvgHeartRate),
		MaxHeartRate:         uint8OrNil(session.MaxHeartRate),
		AvgCadence:           uint8OrNil(session.AvgCadence),
		MaxCadence:           uint8OrNil(session.MaxCadence),
		IntensityFactor:      scaledUint16OrNil(session.IntensityFactor, session.IntensityFactorScaled()),
		TrainingStressScore:  scaledUint16OrNil(session.TrainingStressScore, session.TrainingStressScoreScaled()),
	}
	a.addSessionDetails(session)
	return a
}

func (a *Activity) addSessionDetails(session *mesgdef.Session) {
	a.TotalDescentMeters = uint16OrNil(session.TotalDescent)
	a.AvgGradePercent = scaledSint16OrNil(session.AvgGrade, session.AvgGradeScaled())
	a.AvgPosGradePercent = scaledSint16OrNil(session.AvgPosGrade, session.AvgPosGradeScaled())
	a.AvgNegGradePercent = scaledSint16OrNil(session.AvgNegGrade, session.AvgNegGradeScaled())
	a.MaxPosGradePercent = scaledSint16OrNil(session.MaxPosGrade, session.MaxPosGradeScaled())
	a.MaxNegGradePercent = scaledSint16OrNil(session.MaxNegGrade, session.MaxNegGradeScaled())
	a.ThresholdPowerWatts = uint16OrNil(session.ThresholdPower)
	a.TotalCaloriesKcal = uint16OrNil(session.TotalCalories)
	a.MetabolicCaloriesKcal = uint16OrNil(session.MetabolicCalories)

	if session.LeftRightBalance != typedef.LeftRightBalance100Invalid {
		pct := float64(session.LeftRightBalance&typedef.LeftRightBalance100Mask) / 100
		right := session.LeftRightBalance&typedef.LeftRightBalance100Right != 0
		a.AvgLeftRightBalancePercent, a.AvgLeftRightBalanceRightLeg = &pct, &right
	}
	a.AvgLeftTorqueEffectivenessPercent = scaledUint8OrNil(session.AvgLeftTorqueEffectiveness, session.AvgLeftTorqueEffectivenessScaled())
	a.AvgRightTorqueEffectivenessPercent = scaledUint8OrNil(session.AvgRightTorqueEffectiveness, session.AvgRightTorqueEffectivenessScaled())
	a.AvgLeftPedalSmoothnessPercent = scaledUint8OrNil(session.AvgLeftPedalSmoothness, session.AvgLeftPedalSmoothnessScaled())
	a.AvgRightPedalSmoothnessPercent = scaledUint8OrNil(session.AvgRightPedalSmoothness, session.AvgRightPedalSmoothnessScaled())
	a.AvgCombinedPedalSmoothnessPercent = scaledUint8OrNil(session.AvgCombinedPedalSmoothness, session.AvgCombinedPedalSmoothnessScaled())
}

func samplesFrom(records []*mesgdef.Record) []Sample {
	samples := make([]Sample, 0, len(records))
	for _, rec := range records {
		samples = append(samples, sampleFrom(rec))
	}
	return samples
}

func sampleFrom(rec *mesgdef.Record) Sample {
	s := Sample{
		Time:               rec.Timestamp,
		AltitudeMeters:     scaledUint16OrNil(rec.Altitude, rec.AltitudeScaled()),
		PowerWatts:         uint16IntOrNil(rec.Power),
		HeartRate:          uint8IntOrNil(rec.HeartRate),
		Cadence:            uint8IntOrNil(rec.Cadence),
		SpeedMps:           scaledUint16OrNil(rec.Speed, rec.SpeedScaled()),
		TemperatureCelsius: sint8OrNil(rec.Temperature),
		GradePercent:       scaledSint16OrNil(rec.Grade, rec.GradeScaled()),
		CaloriesKcal:       uint16IntOrNil(rec.Calories),

		LeftTorqueEffectivenessPercent:  scaledUint8OrNil(rec.LeftTorqueEffectiveness, rec.LeftTorqueEffectivenessScaled()),
		RightTorqueEffectivenessPercent: scaledUint8OrNil(rec.RightTorqueEffectiveness, rec.RightTorqueEffectivenessScaled()),
		LeftPedalSmoothnessPercent:      scaledUint8OrNil(rec.LeftPedalSmoothness, rec.LeftPedalSmoothnessScaled()),
		RightPedalSmoothnessPercent:     scaledUint8OrNil(rec.RightPedalSmoothness, rec.RightPedalSmoothnessScaled()),
		CombinedPedalSmoothnessPercent:  scaledUint8OrNil(rec.CombinedPedalSmoothness, rec.CombinedPedalSmoothnessScaled()),
		GpsAccuracyMeters:               uint8IntOrNil(rec.GpsAccuracy),
		Resistance:                      uint8IntOrNil(rec.Resistance),
	}
	if rec.PositionLat != basetype.Sint32Invalid && rec.PositionLong != basetype.Sint32Invalid {
		lat, lon := rec.PositionLatDegrees(), rec.PositionLongDegrees()
		s.Lat, s.Lon = &lat, &lon
	}
	if rec.LeftRightBalance != typedef.LeftRightBalanceInvalid {
		pct := float64(rec.LeftRightBalance & typedef.LeftRightBalanceMask)
		right := rec.LeftRightBalance&typedef.LeftRightBalanceRight != 0
		s.LeftRightBalancePercent, s.LeftRightBalanceRightLeg = &pct, &right
	}
	return s
}

// markIndoor decides Indoor from the sub-sport and the samples, dropping a distance nothing measured.
func (a *Activity) markIndoor(subSport typedef.SubSport) {
	var hasPosition, hasSpeed bool
	for _, s := range a.Samples {
		hasPosition = hasPosition || s.Lat != nil
		hasSpeed = hasSpeed || (s.SpeedMps != nil && *s.SpeedMps > 0)
	}
	// Without a position or a speed nothing measured a distance: a 0 the
	// device wrote anyway means "none", not a ride that went nowhere.
	if !hasPosition && !hasSpeed && a.DistanceMeters != nil && *a.DistanceMeters == 0 {
		a.DistanceMeters = nil
	}
	a.Indoor = indoorSubSports[subSport] || (!hasPosition && a.DistanceMeters == nil)
}

func lapsFrom(fitLaps []*mesgdef.Lap) []Lap {
	laps := make([]Lap, 0, len(fitLaps))
	for _, lap := range fitLaps {
		// Unlike Session, the FIT spec doesn't require TotalElapsedTime on a
		// Lap message — a lap we can't even place in time isn't a usable
		// split, so skip it rather than store a nonsense duration.
		if lap.TotalElapsedTime == basetype.Uint32Invalid {
			continue
		}
		laps = append(laps, Lap{
			StartedAt:      lap.StartTime,
			ElapsedSeconds: int(lap.TotalElapsedTimeScaled()),
			DistanceMeters: scaledUint32OrNil(lap.TotalDistance, lap.TotalDistanceScaled()),
			AvgPowerWatts:  uint16OrNil(lap.AvgPower),
			MaxPowerWatts:  uint16OrNil(lap.MaxPower),
			AvgHeartRate:   uint8OrNil(lap.AvgHeartRate),
			MaxHeartRate:   uint8OrNil(lap.MaxHeartRate),
			AvgSpeedMps:    scaledUint16OrNil(lap.AvgSpeed, lap.AvgSpeedScaled()),
			MaxSpeedMps:    scaledUint16OrNil(lap.MaxSpeed, lap.MaxSpeedScaled()),
		})
	}
	return laps
}

// indoorSubSports are the sub-sports a device writes for a ride that went
// nowhere: a trainer, a spin bike, a virtual ride (Zwift and the like).
var indoorSubSports = map[typedef.SubSport]bool{
	typedef.SubSportIndoorCycling:   true,
	typedef.SubSportSpin:            true,
	typedef.SubSportVirtualActivity: true,
}

func uint8OrNil(v uint8) *float64 {
	if v == basetype.Uint8Invalid {
		return nil
	}
	f := float64(v)
	return &f
}

func uint16OrNil(v uint16) *float64 {
	if v == basetype.Uint16Invalid {
		return nil
	}
	f := float64(v)
	return &f
}

func uint8IntOrNil(v uint8) *int {
	if v == basetype.Uint8Invalid {
		return nil
	}
	i := int(v)
	return &i
}

func uint16IntOrNil(v uint16) *int {
	if v == basetype.Uint16Invalid {
		return nil
	}
	i := int(v)
	return &i
}

func sint8OrNil(v int8) *float64 {
	if v == basetype.Sint8Invalid {
		return nil
	}
	f := float64(v)
	return &f
}

func scaledUint16OrNil(raw uint16, scaled float64) *float64 {
	if raw == basetype.Uint16Invalid {
		return nil
	}
	return &scaled
}

func scaledUint32OrNil(raw uint32, scaled float64) *float64 {
	if raw == basetype.Uint32Invalid {
		return nil
	}
	return &scaled
}

func scaledSint16OrNil(raw int16, scaled float64) *float64 {
	if raw == basetype.Sint16Invalid {
		return nil
	}
	return &scaled
}

func scaledUint8OrNil(raw uint8, scaled float64) *float64 {
	if raw == basetype.Uint8Invalid {
		return nil
	}
	return &scaled
}
