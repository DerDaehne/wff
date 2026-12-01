package fitparse_test

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"github.com/muktihari/fit/encoder"
	"github.com/muktihari/fit/profile/basetype"
	"github.com/muktihari/fit/profile/mesgdef"
	"github.com/muktihari/fit/profile/typedef"
	"github.com/muktihari/fit/proto"

	"github.com/DerDaehne/wff/internal/fitparse"
	"github.com/DerDaehne/wff/internal/fitparse/fitfixture"
)

func TestParseReadsFileIDSessionTotalsAndEverySample(t *testing.T) {
	created := time.Date(2026, 7, 20, 8, 0, 0, 0, time.UTC)
	data := fitfixture.ValidActivity(123456, created, 30)

	act, err := fitparse.Parse(data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	if act.FileID.SerialNumber != 123456 {
		t.Errorf("SerialNumber = %d, want 123456", act.FileID.SerialNumber)
	}
	if !act.FileID.TimeCreated.Equal(created) {
		t.Errorf("TimeCreated = %v, want %v", act.FileID.TimeCreated, created)
	}
	if act.Sport != "cycling" {
		t.Errorf("Sport = %q, want %q", act.Sport, "cycling")
	}
	if act.ElapsedSeconds != 30 || act.MovingSeconds != 30 {
		t.Errorf("Elapsed/MovingSeconds = %d/%d, want 30/30", act.ElapsedSeconds, act.MovingSeconds)
	}
	if act.AvgPowerWatts == nil || *act.AvgPowerWatts != 180 {
		t.Errorf("AvgPowerWatts = %v, want 180", act.AvgPowerWatts)
	}
	if act.NormalizedPowerWatts == nil || *act.NormalizedPowerWatts != 190 {
		t.Errorf("NormalizedPowerWatts = %v, want 190", act.NormalizedPowerWatts)
	}
	if len(act.Samples) != 30 {
		t.Fatalf("len(Samples) = %d, want 30", len(act.Samples))
	}
}

func TestParseConvertsSemicirclesToDegrees(t *testing.T) {
	created := time.Date(2026, 7, 20, 8, 0, 0, 0, time.UTC)
	data := fitfixture.ValidActivity(1, created, 3)

	act, err := fitparse.Parse(data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	// Record index 1 (i%3 != 0) has GPS set: semicircles 500_000_001 / 100_000_001.
	sample := act.Samples[1]
	if sample.Lat == nil || sample.Lon == nil {
		t.Fatalf("sample 1: Lat/Lon = %v/%v, want non-nil", sample.Lat, sample.Lon)
	}
	const semicircleToDegrees = 180.0 / (1 << 31)
	wantLat := float64(500_000_001) * semicircleToDegrees
	wantLon := float64(100_000_001) * semicircleToDegrees
	if diff := *sample.Lat - wantLat; diff > 1e-9 || diff < -1e-9 {
		t.Errorf("Lat = %v, want %v", *sample.Lat, wantLat)
	}
	if diff := *sample.Lon - wantLon; diff > 1e-9 || diff < -1e-9 {
		t.Errorf("Lon = %v, want %v", *sample.Lon, wantLon)
	}
}

func TestParseLeavesUnrecordedSampleFieldsNil(t *testing.T) {
	created := time.Date(2026, 7, 20, 8, 0, 0, 0, time.UTC)
	data := fitfixture.ValidActivity(1, created, 3)

	act, err := fitparse.Parse(data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	// Record index 0 (i%3 == 0) has no GPS/altitude/temperature set by the fixture.
	sample := act.Samples[0]
	if sample.Lat != nil || sample.Lon != nil {
		t.Errorf("sample 0: Lat/Lon = %v/%v, want nil (indoor-style record with no GPS)", sample.Lat, sample.Lon)
	}
	if sample.AltitudeMeters != nil {
		t.Errorf("sample 0: AltitudeMeters = %v, want nil", *sample.AltitudeMeters)
	}
	if sample.TemperatureCelsius != nil {
		t.Errorf("sample 0: TemperatureCelsius = %v, want nil", *sample.TemperatureCelsius)
	}
	// Power/HeartRate/Cadence/Speed are always set by the fixture, even on
	// "indoor" records, so they must not be nil.
	if sample.PowerWatts == nil {
		t.Errorf("sample 0: PowerWatts = nil, want set")
	}
}

var extendedSessionFields = []floatField[*fitparse.Activity]{
	{"TotalDescentMeters", func(a *fitparse.Activity) *float64 { return a.TotalDescentMeters }, 38},
	{"AvgGradePercent", func(a *fitparse.Activity) *float64 { return a.AvgGradePercent }, 1.5},
	{"AvgPosGradePercent", func(a *fitparse.Activity) *float64 { return a.AvgPosGradePercent }, 3.2},
	{"AvgNegGradePercent", func(a *fitparse.Activity) *float64 { return a.AvgNegGradePercent }, -2.8},
	{"MaxPosGradePercent", func(a *fitparse.Activity) *float64 { return a.MaxPosGradePercent }, 9},
	{"MaxNegGradePercent", func(a *fitparse.Activity) *float64 { return a.MaxNegGradePercent }, -6.5},
	{"ThresholdPowerWatts", func(a *fitparse.Activity) *float64 { return a.ThresholdPowerWatts }, 250},
	{"TotalCaloriesKcal", func(a *fitparse.Activity) *float64 { return a.TotalCaloriesKcal }, 620},
	{"MetabolicCaloriesKcal", func(a *fitparse.Activity) *float64 { return a.MetabolicCaloriesKcal }, 700},
	{"AvgLeftRightBalancePercent", func(a *fitparse.Activity) *float64 { return a.AvgLeftRightBalancePercent }, 47},
	{"AvgLeftTorqueEffectivenessPercent", func(a *fitparse.Activity) *float64 { return a.AvgLeftTorqueEffectivenessPercent }, 81},
	{"AvgRightTorqueEffectivenessPercent", func(a *fitparse.Activity) *float64 { return a.AvgRightTorqueEffectivenessPercent }, 83},
	{"AvgLeftPedalSmoothnessPercent", func(a *fitparse.Activity) *float64 { return a.AvgLeftPedalSmoothnessPercent }, 21},
	{"AvgRightPedalSmoothnessPercent", func(a *fitparse.Activity) *float64 { return a.AvgRightPedalSmoothnessPercent }, 23},
	{"AvgCombinedPedalSmoothnessPercent", func(a *fitparse.Activity) *float64 { return a.AvgCombinedPedalSmoothnessPercent }, 31},
}

func TestParseReadsExtendedSessionFields(t *testing.T) {
	created := time.Date(2026, 7, 20, 8, 0, 0, 0, time.UTC)
	data := fitfixture.ValidActivity(1, created, 3)

	act, err := fitparse.Parse(data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	checkFloatFields(t, act, extendedSessionFields)
	if act.AvgLeftRightBalanceRightLeg == nil || !*act.AvgLeftRightBalanceRightLeg {
		t.Errorf("AvgLeftRightBalanceRightLeg = %v, want true", act.AvgLeftRightBalanceRightLeg)
	}
}

func TestParseReadsExtendedSampleFields(t *testing.T) {
	created := time.Date(2026, 7, 20, 8, 0, 0, 0, time.UTC)
	data := fitfixture.ValidActivity(1, created, 3)

	act, err := fitparse.Parse(data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	s := act.Samples[1]
	if s.GradePercent == nil || *s.GradePercent != 2.5 {
		t.Errorf("GradePercent = %v, want 2.5", s.GradePercent)
	}
	if s.CaloriesKcal == nil || *s.CaloriesKcal != 1 {
		t.Errorf("CaloriesKcal = %v, want 1", s.CaloriesKcal)
	}
	if s.LeftRightBalancePercent == nil || *s.LeftRightBalancePercent != 48 {
		t.Errorf("LeftRightBalancePercent = %v, want 48", s.LeftRightBalancePercent)
	}
	if s.LeftRightBalanceRightLeg == nil || !*s.LeftRightBalanceRightLeg {
		t.Errorf("LeftRightBalanceRightLeg = %v, want true", s.LeftRightBalanceRightLeg)
	}
	if s.LeftTorqueEffectivenessPercent == nil || *s.LeftTorqueEffectivenessPercent != 80 {
		t.Errorf("LeftTorqueEffectivenessPercent = %v, want 80", s.LeftTorqueEffectivenessPercent)
	}
	if s.RightTorqueEffectivenessPercent == nil || *s.RightTorqueEffectivenessPercent != 82 {
		t.Errorf("RightTorqueEffectivenessPercent = %v, want 82", s.RightTorqueEffectivenessPercent)
	}
	if s.LeftPedalSmoothnessPercent == nil || *s.LeftPedalSmoothnessPercent != 20 {
		t.Errorf("LeftPedalSmoothnessPercent = %v, want 20", s.LeftPedalSmoothnessPercent)
	}
	if s.RightPedalSmoothnessPercent == nil || *s.RightPedalSmoothnessPercent != 22 {
		t.Errorf("RightPedalSmoothnessPercent = %v, want 22", s.RightPedalSmoothnessPercent)
	}
	if s.CombinedPedalSmoothnessPercent == nil || *s.CombinedPedalSmoothnessPercent != 30 {
		t.Errorf("CombinedPedalSmoothnessPercent = %v, want 30", s.CombinedPedalSmoothnessPercent)
	}
	if s.GpsAccuracyMeters == nil || *s.GpsAccuracyMeters != 3 {
		t.Errorf("GpsAccuracyMeters = %v, want 3", s.GpsAccuracyMeters)
	}
	if s.Resistance == nil || *s.Resistance != 50 {
		t.Errorf("Resistance = %v, want 50", s.Resistance)
	}
}

var firstLapFields = []floatField[fitparse.Lap]{
	{"Laps[0].DistanceMeters", func(l fitparse.Lap) *float64 { return l.DistanceMeters }, 50},
	{"Laps[0].AvgPowerWatts", func(l fitparse.Lap) *float64 { return l.AvgPowerWatts }, 170},
	{"Laps[0].MaxPowerWatts", func(l fitparse.Lap) *float64 { return l.MaxPowerWatts }, 220},
	{"Laps[0].AvgHeartRate", func(l fitparse.Lap) *float64 { return l.AvgHeartRate }, 130},
	{"Laps[0].MaxHeartRate", func(l fitparse.Lap) *float64 { return l.MaxHeartRate }, 150},
	{"Laps[0].AvgSpeedMps", func(l fitparse.Lap) *float64 { return l.AvgSpeedMps }, 5},
	{"Laps[0].MaxSpeedMps", func(l fitparse.Lap) *float64 { return l.MaxSpeedMps }, 6},
}

func TestParseReadsDeviceLapsAndLeavesUnsetLapFieldsNil(t *testing.T) {
	created := time.Date(2026, 7, 20, 8, 0, 0, 0, time.UTC)
	data := fitfixture.ValidActivity(1, created, 30)

	act, err := fitparse.Parse(data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	if len(act.Laps) != 2 {
		t.Fatalf("len(Laps) = %d, want 2", len(act.Laps))
	}

	lap1 := act.Laps[0]
	if !lap1.StartedAt.Equal(created) {
		t.Errorf("Laps[0].StartedAt = %v, want %v", lap1.StartedAt, created)
	}
	if lap1.ElapsedSeconds != 10 {
		t.Errorf("Laps[0].ElapsedSeconds = %d, want 10", lap1.ElapsedSeconds)
	}
	checkFloatFields(t, lap1, firstLapFields)

	lap2 := act.Laps[1]
	if lap2.ElapsedSeconds != 20 {
		t.Errorf("Laps[1].ElapsedSeconds = %d, want 20", lap2.ElapsedSeconds)
	}
	// lap2 leaves distance/power/HR/speed unset by the fixture — must be nil,
	// not a zero-valued 0.
	if lap2.DistanceMeters != nil {
		t.Errorf("Laps[1].DistanceMeters = %v, want nil", *lap2.DistanceMeters)
	}
	if lap2.AvgPowerWatts != nil {
		t.Errorf("Laps[1].AvgPowerWatts = %v, want nil", *lap2.AvgPowerWatts)
	}
}

// floatField names one optional float of a parsed T and the value the fixture wrote into it.
type floatField[T any] struct {
	name string
	got  func(T) *float64
	want float64
}

func checkFloatFields[T any](t *testing.T, parsed T, fields []floatField[T]) {
	t.Helper()
	for _, f := range fields {
		if got := f.got(parsed); got == nil || *got != f.want {
			t.Errorf("%s = %v, want %v", f.name, valueOf(got), f.want)
		}
	}
}

func valueOf(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func TestParseTruncatedFileIsRejected(t *testing.T) {
	created := time.Date(2026, 7, 20, 8, 0, 0, 0, time.UTC)
	valid := fitfixture.ValidActivity(1, created, 5)
	corrupted := fitfixture.Truncate(valid)

	_, err := fitparse.Parse(corrupted)
	if !errors.Is(err, fitparse.ErrCorrupted) && !errors.Is(err, fitparse.ErrNotFITFile) {
		t.Fatalf("Parse(corrupted) = %v, want ErrCorrupted or ErrNotFITFile", err)
	}
}

func TestParseEmptyInputIsNotAFITFile(t *testing.T) {
	_, err := fitparse.Parse(nil)
	if !errors.Is(err, fitparse.ErrNotFITFile) {
		t.Fatalf("Parse(empty) = %v, want ErrNotFITFile", err)
	}
}

func TestParseGarbageFailsWithoutPanicking(t *testing.T) {
	garbage := []byte{0x00, 0x01, 0x02, 0x03, 0xFF, 0xFE, 0xFD, 'A', 'B', 'C'}
	_, err := fitparse.Parse(garbage)
	if err == nil {
		t.Fatalf("Parse(garbage) = nil error, want an error")
	}
}

// A ride on a trainer (#1954): the device's sub-sport says so, or nothing in
// the file measured a position or a distance. A 0 distance without either
// is "none", never a ride that went nowhere.
func TestParseRecognisesTrainerRides(t *testing.T) {
	created := time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC)
	cases := []struct {
		name         string
		data         []byte
		wantIndoor   bool
		wantSubSport string
	}{
		{"trainer with sub-sport", fitfixture.HeartRateOnlyActivity(1, created, 60, typedef.SubSportIndoorCycling, false), true, "indoor_cycling"},
		{"trainer without sub-sport, distance 0", fitfixture.HeartRateOnlyActivity(2, created, 60, typedef.SubSportInvalid, true), true, ""},
		{"virtual ride", fitfixture.HeartRateOnlyActivity(3, created, 60, typedef.SubSportVirtualActivity, false), true, "virtual_activity"},
		{"outdoor ride with GPS", fitfixture.ValidActivity(4, created, 30), false, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			act, err := fitparse.Parse(c.data)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if act.Indoor != c.wantIndoor {
				t.Errorf("Indoor = %v, want %v", act.Indoor, c.wantIndoor)
			}
			if act.SubSport != c.wantSubSport {
				t.Errorf("SubSport = %q, want %q", act.SubSport, c.wantSubSport)
			}
			if c.wantIndoor && act.DistanceMeters != nil {
				t.Errorf("DistanceMeters = %v, want nil on a trainer", *act.DistanceMeters)
			}
			if c.wantIndoor && (act.MovingSeconds != 60 || act.AvgHeartRate == nil) {
				t.Errorf("trainer ride lost its time or heart rate: moving %d, avg HR %v", act.MovingSeconds, act.AvgHeartRate)
			}
		})
	}
}

func TestParseFileWithBadChecksumIsCorrupted(t *testing.T) {
	data := fitfixture.ValidActivity(1, time.Date(2026, 7, 20, 8, 0, 0, 0, time.UTC), 5)
	data[len(data)-1] ^= 0xFF

	_, err := fitparse.Parse(data)
	if !errors.Is(err, fitparse.ErrCorrupted) {
		t.Fatalf("Parse(bad checksum) = %v, want ErrCorrupted", err)
	}
}

var noActivityCases = []struct {
	name     string
	messages []proto.Message
}{
	{"a course file", []proto.Message{fileIDMesg(typedef.FileCourse), recordMesg()}},
	{"an activity without a session", []proto.Message{fileIDMesg(typedef.FileActivity), recordMesg()}},
	{"a session without elapsed time", []proto.Message{fileIDMesg(typedef.FileActivity), recordMesg(), sessionMesg(basetype.Uint32Invalid)}},
}

func TestParseFileWithoutCompleteActivityIsRejected(t *testing.T) {
	for _, c := range noActivityCases {
		t.Run(c.name, func(t *testing.T) {
			_, err := fitparse.Parse(encodeFIT(t, c.messages...))
			if !errors.Is(err, fitparse.ErrNoActivity) {
				t.Fatalf("Parse = %v, want ErrNoActivity", err)
			}
		})
	}
}

func TestParseSkipsLapWithoutElapsedTime(t *testing.T) {
	data := encodeFIT(t, fileIDMesg(typedef.FileActivity), recordMesg(),
		lapMesg(basetype.Uint32Invalid), lapMesg(10_000), sessionMesg(10_000))

	act, err := fitparse.Parse(data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(act.Laps) != 1 || act.Laps[0].ElapsedSeconds != 10 {
		t.Fatalf("Laps = %+v, want only the 10 s lap", act.Laps)
	}
}

var fixtureStart = time.Date(2026, 7, 20, 8, 0, 0, 0, time.UTC)

func fileIDMesg(fileType typedef.File) proto.Message {
	fileID := mesgdef.NewFileId(nil)
	fileID.Type = fileType
	fileID.Manufacturer = typedef.ManufacturerDevelopment
	fileID.Product = 1
	fileID.SerialNumber = 1
	fileID.TimeCreated = fixtureStart
	return fileID.ToMesg(nil)
}

func recordMesg() proto.Message {
	rec := mesgdef.NewRecord(nil)
	rec.Timestamp = fixtureStart
	rec.HeartRate = 120
	return rec.ToMesg(nil)
}

func lapMesg(elapsedMillis uint32) proto.Message {
	lap := mesgdef.NewLap(nil)
	lap.Timestamp = fixtureStart.Add(10 * time.Second)
	lap.StartTime = fixtureStart
	lap.TotalElapsedTime = elapsedMillis
	return lap.ToMesg(nil)
}

func sessionMesg(elapsedMillis uint32) proto.Message {
	session := mesgdef.NewSession(nil)
	session.Timestamp = fixtureStart.Add(10 * time.Second)
	session.StartTime = fixtureStart
	session.Sport = typedef.SportCycling
	session.TotalElapsedTime = elapsedMillis
	return session.ToMesg(nil)
}

func encodeFIT(t *testing.T, messages ...proto.Message) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := encoder.New(&buf).Encode(&proto.FIT{Messages: messages}); err != nil {
		t.Fatalf("encode FIT: %v", err)
	}
	return buf.Bytes()
}
