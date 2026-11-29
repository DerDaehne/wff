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
	session := fileActivity.Sessions[0]
	if session.TotalElapsedTime == basetype.Uint32Invalid {
		return nil, ErrNoActivity
	}

	a := &Activity{
		FileID: FileID{
			SerialNumber: fileActivity.FileId.SerialNumber,
			TimeCreated:  fileActivity.FileId.TimeCreated,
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

		TotalDescentMeters:    uint16OrNil(session.TotalDescent),
		AvgGradePercent:       scaledSint16OrNil(session.AvgGrade, session.AvgGradeScaled()),
		AvgPosGradePercent:    scaledSint16OrNil(session.AvgPosGrade, session.AvgPosGradeScaled()),
		AvgNegGradePercent:    scaledSint16OrNil(session.AvgNegGrade, session.AvgNegGradeScaled()),
		MaxPosGradePercent:    scaledSint16OrNil(session.MaxPosGrade, session.MaxPosGradeScaled()),
		MaxNegGradePercent:    scaledSint16OrNil(session.MaxNegGrade, session.MaxNegGradeScaled()),
		ThresholdPowerWatts:   uint16OrNil(session.ThresholdPower),
		TotalCaloriesKcal:     uint16OrNil(session.TotalCalories),
		MetabolicCaloriesKcal: uint16OrNil(session.MetabolicCalories),

		AvgLeftTorqueEffectivenessPercent:  scaledUint8OrNil(session.AvgLeftTorqueEffectiveness, session.AvgLeftTorqueEffectivenessScaled()),
		AvgRightTorqueEffectivenessPercent: scaledUint8OrNil(session.AvgRightTorqueEffectiveness, session.AvgRightTorqueEffectivenessScaled()),
		AvgLeftPedalSmoothnessPercent:      scaledUint8OrNil(session.AvgLeftPedalSmoothness, session.AvgLeftPedalSmoothnessScaled()),
		AvgRightPedalSmoothnessPercent:     scaledUint8OrNil(session.AvgRightPedalSmoothness, session.AvgRightPedalSmoothnessScaled()),
		AvgCombinedPedalSmoothnessPercent:  scaledUint8OrNil(session.AvgCombinedPedalSmoothness, session.AvgCombinedPedalSmoothnessScaled()),
	}
	if session.LeftRightBalance != typedef.LeftRightBalance100Invalid {
		pct := float64(session.LeftRightBalance&typedef.LeftRightBalance100Mask) / 100
		right := session.LeftRightBalance&typedef.LeftRightBalance100Right != 0
		a.AvgLeftRightBalancePercent, a.AvgLeftRightBalanceRightLeg = &pct, &right
	}

	a.Samples = make([]Sample, 0, len(fileActivity.Records))
	var hasPosition, hasSpeed bool
	for _, rec := range fileActivity.Records {
		s := Sample{Time: rec.Timestamp}
		if rec.PositionLat != basetype.Sint32Invalid && rec.PositionLong != basetype.Sint32Invalid {
			lat, lon := rec.PositionLatDegrees(), rec.PositionLongDegrees()
			s.Lat, s.Lon = &lat, &lon
		}
		if rec.Altitude != basetype.Uint16Invalid {
			v := rec.AltitudeScaled()
			s.AltitudeMeters = &v
		}
		if rec.Power != basetype.Uint16Invalid {
			v := int(rec.Power)
			s.PowerWatts = &v
		}
		if rec.HeartRate != basetype.Uint8Invalid {
			v := int(rec.HeartRate)
			s.HeartRate = &v
		}
		if rec.Cadence != basetype.Uint8Invalid {
			v := int(rec.Cadence)
			s.Cadence = &v
		}
		if rec.Speed != basetype.Uint16Invalid {
			v := rec.SpeedScaled()
			s.SpeedMps = &v
		}
		if rec.Temperature != basetype.Sint8Invalid {
			v := float64(rec.Temperature)
			s.TemperatureCelsius = &v
		}
		if rec.Grade != basetype.Sint16Invalid {
			v := rec.GradeScaled()
			s.GradePercent = &v
		}
		if rec.Calories != basetype.Uint16Invalid {
			v := int(rec.Calories)
			s.CaloriesKcal = &v
		}
		if rec.LeftRightBalance != typedef.LeftRightBalanceInvalid {
			pct := float64(rec.LeftRightBalance & typedef.LeftRightBalanceMask)
			right := rec.LeftRightBalance&typedef.LeftRightBalanceRight != 0
			s.LeftRightBalancePercent, s.LeftRightBalanceRightLeg = &pct, &right
		}
		if rec.LeftTorqueEffectiveness != basetype.Uint8Invalid {
			v := rec.LeftTorqueEffectivenessScaled()
			s.LeftTorqueEffectivenessPercent = &v
		}
		if rec.RightTorqueEffectiveness != basetype.Uint8Invalid {
			v := rec.RightTorqueEffectivenessScaled()
			s.RightTorqueEffectivenessPercent = &v
		}
		if rec.LeftPedalSmoothness != basetype.Uint8Invalid {
			v := rec.LeftPedalSmoothnessScaled()
			s.LeftPedalSmoothnessPercent = &v
		}
		if rec.RightPedalSmoothness != basetype.Uint8Invalid {
			v := rec.RightPedalSmoothnessScaled()
			s.RightPedalSmoothnessPercent = &v
		}
		if rec.CombinedPedalSmoothness != basetype.Uint8Invalid {
			v := rec.CombinedPedalSmoothnessScaled()
			s.CombinedPedalSmoothnessPercent = &v
		}
		if rec.GpsAccuracy != basetype.Uint8Invalid {
			v := int(rec.GpsAccuracy)
			s.GpsAccuracyMeters = &v
		}
		if rec.Resistance != basetype.Uint8Invalid {
			v := int(rec.Resistance)
			s.Resistance = &v
		}
		a.Samples = append(a.Samples, s)
		hasPosition = hasPosition || s.Lat != nil
		hasSpeed = hasSpeed || (s.SpeedMps != nil && *s.SpeedMps > 0)
	}

	if session.SubSport != typedef.SubSportInvalid {
		a.SubSport = session.SubSport.String()
	}
	// Without a position or a speed nothing measured a distance: a 0 the
	// device wrote anyway means "none", not a ride that went nowhere.
	if !hasPosition && !hasSpeed && a.DistanceMeters != nil && *a.DistanceMeters == 0 {
		a.DistanceMeters = nil
	}
	a.Indoor = indoorSubSports[session.SubSport] || (!hasPosition && a.DistanceMeters == nil)

	a.Laps = make([]Lap, 0, len(fileActivity.Laps))
	for _, lap := range fileActivity.Laps {
		// Unlike Session, the FIT spec doesn't require TotalElapsedTime on a
		// Lap message — a lap we can't even place in time isn't a usable
		// split, so skip it rather than store a nonsense duration.
		if lap.TotalElapsedTime == basetype.Uint32Invalid {
			continue
		}
		l := Lap{
			StartedAt:      lap.StartTime,
			ElapsedSeconds: int(lap.TotalElapsedTimeScaled()),
			DistanceMeters: scaledUint32OrNil(lap.TotalDistance, lap.TotalDistanceScaled()),
			AvgPowerWatts:  uint16OrNil(lap.AvgPower),
			MaxPowerWatts:  uint16OrNil(lap.MaxPower),
			AvgHeartRate:   uint8OrNil(lap.AvgHeartRate),
			MaxHeartRate:   uint8OrNil(lap.MaxHeartRate),
			AvgSpeedMps:    scaledUint16OrNil(lap.AvgSpeed, lap.AvgSpeedScaled()),
			MaxSpeedMps:    scaledUint16OrNil(lap.MaxSpeed, lap.MaxSpeedScaled()),
		}
		a.Laps = append(a.Laps, l)
	}

	return a, nil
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
