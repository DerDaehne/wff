// Package fitfixture encodes synthetic .fit files for tests, as the FIT SDK's samples may not be redistributed.
package fitfixture

import (
	"bytes"
	"time"

	"github.com/muktihari/fit/encoder"
	"github.com/muktihari/fit/profile/mesgdef"
	"github.com/muktihari/fit/profile/typedef"
	"github.com/muktihari/fit/proto"
)

// ValidActivity encodes a ride of numRecords 1 Hz records (every third without GPS, altitude, temperature).
func ValidActivity(serialNumber uint32, timeCreated time.Time, numRecords int) []byte {
	messages := []proto.Message{fileIDMesg(serialNumber, timeCreated)}
	for i := 0; i < numRecords; i++ {
		messages = append(messages, validRecord(timeCreated, i).ToMesg(nil))
	}
	messages = append(messages, validLaps(timeCreated)...)

	endTime := timeCreated.Add(time.Duration(numRecords) * time.Second)
	session := validSession(timeCreated, endTime, numRecords)
	messages = append(messages, session.ToMesg(nil), activityMesg(endTime, session.TotalTimerTime))
	return encode(messages)
}

func validRecord(timeCreated time.Time, i int) *mesgdef.Record {
	rec := mesgdef.NewRecord(nil)
	rec.Timestamp = timeCreated.Add(time.Duration(i) * time.Second)
	rec.Power = uint16(150 + i%50)
	rec.HeartRate = uint8(120 + i%30)
	rec.Cadence = uint8(80 + i%10)
	rec.Speed = uint16(5000 + uint16(i%1000)) // scaled: m/s * 1000
	rec.Calories = uint16(i)
	rec.GpsAccuracy = 3
	rec.Resistance = 50
	rec.LeftTorqueEffectiveness = 160                         // scaled /2: 80%
	rec.RightTorqueEffectiveness = 164                        // scaled /2: 82%
	rec.LeftPedalSmoothness = 40                              // scaled /2: 20%
	rec.RightPedalSmoothness = 44                             // scaled /2: 22%
	rec.CombinedPedalSmoothness = 60                          // scaled /2: 30%
	rec.LeftRightBalance = typedef.LeftRightBalanceRight | 48 // right leg, 48%
	rec.Grade = 250                                           // scaled /100: 2.5%

	if i%3 != 0 {
		rec.PositionLat = int32(500_000_000 + i)
		rec.PositionLong = int32(100_000_000 + i)
		rec.Altitude = uint16(6000 + i) // scaled: (raw/5)-500 meters
		rec.Temperature = 18
	}
	return rec
}

func validLaps(timeCreated time.Time) []proto.Message {
	lap1 := mesgdef.NewLap(nil)
	lap1.Timestamp = timeCreated.Add(10 * time.Second)
	lap1.StartTime = timeCreated
	lap1.TotalElapsedTime = 10_000 // scaled /1000: 10s
	lap1.TotalDistance = 5000      // scaled /100: 50m
	lap1.AvgPower = 170
	lap1.MaxPower = 220
	lap1.AvgHeartRate = 130
	lap1.MaxHeartRate = 150
	lap1.AvgSpeed = 5000 // scaled /1000: 5 m/s
	lap1.MaxSpeed = 6000 // scaled /1000: 6 m/s

	// Lap durations are fixed, not derived from numRecords: Parse does not cross-check them with the samples.
	lap2 := mesgdef.NewLap(nil)
	lap2.StartTime = timeCreated.Add(10 * time.Second)
	lap2.Timestamp = lap2.StartTime.Add(20 * time.Second)
	lap2.TotalElapsedTime = 20_000 // scaled /1000: 20s
	return []proto.Message{lap1.ToMesg(nil), lap2.ToMesg(nil)}
}

func validSession(timeCreated, endTime time.Time, numRecords int) *mesgdef.Session {
	session := mesgdef.NewSession(nil)
	session.Timestamp = endTime
	session.StartTime = timeCreated
	session.Sport = typedef.SportCycling
	session.TotalElapsedTime = uint32(numRecords * 1000)
	session.TotalTimerTime = uint32(numRecords * 1000)
	session.TotalDistance = uint32(numRecords * 500)
	session.TotalAscent = 42
	session.AvgPower = 180
	session.MaxPower = 300
	session.NormalizedPower = 190
	session.AvgHeartRate = 140
	session.MaxHeartRate = 175
	session.AvgCadence = 85
	session.MaxCadence = 95
	session.TotalDescent = 38
	session.AvgGrade = 150     // scaled /100: 1.5%
	session.AvgPosGrade = 320  // scaled /100: 3.2%
	session.AvgNegGrade = -280 // scaled /100: -2.8%
	session.MaxPosGrade = 900  // scaled /100: 9%
	session.MaxNegGrade = -650 // scaled /100: -6.5%
	session.ThresholdPower = 250
	session.TotalCalories = 620
	session.MetabolicCalories = 700
	session.AvgLeftTorqueEffectiveness = 162                           // scaled /2: 81%
	session.AvgRightTorqueEffectiveness = 166                          // scaled /2: 83%
	session.AvgLeftPedalSmoothness = 42                                // scaled /2: 21%
	session.AvgRightPedalSmoothness = 46                               // scaled /2: 23%
	session.AvgCombinedPedalSmoothness = 62                            // scaled /2: 31%
	session.LeftRightBalance = typedef.LeftRightBalance100Right | 4700 // right leg, 47%
	return session
}

// HeartRateOnlyActivity encodes a trainer ride: heart rate only, the given sub-sport, optionally a 0 distance.
func HeartRateOnlyActivity(serialNumber uint32, timeCreated time.Time, numRecords int, subSport typedef.SubSport, zeroDistance bool) []byte {
	messages := []proto.Message{fileIDMesg(serialNumber, timeCreated)}
	for i := 0; i < numRecords; i++ {
		rec := mesgdef.NewRecord(nil)
		rec.Timestamp = timeCreated.Add(time.Duration(i) * time.Second)
		rec.HeartRate = uint8(125 + i%25)
		messages = append(messages, rec.ToMesg(nil))
	}

	endTime := timeCreated.Add(time.Duration(numRecords) * time.Second)
	session := mesgdef.NewSession(nil)
	session.Timestamp = endTime
	session.StartTime = timeCreated
	session.Sport = typedef.SportCycling
	session.SubSport = subSport
	session.TotalElapsedTime = uint32(numRecords * 1000)
	session.TotalTimerTime = uint32(numRecords * 1000)
	if zeroDistance {
		session.TotalDistance = 0
	}
	session.AvgHeartRate = 137
	session.MaxHeartRate = 149
	messages = append(messages, session.ToMesg(nil), activityMesg(endTime, session.TotalTimerTime))
	return encode(messages)
}

// Truncate cuts off the last 4 bytes, the CRC and the end of the last message, so the file ends early.
func Truncate(valid []byte) []byte {
	return valid[:len(valid)-4]
}

// DuplicateTimestampActivity repeats record 1's timestamp on record 2, as devices do around a pause or lap.
func DuplicateTimestampActivity(serialNumber uint32, timeCreated time.Time, numRecords int) []byte {
	messages := []proto.Message{fileIDMesg(serialNumber, timeCreated)}
	for i := 0; i < numRecords; i++ {
		offset := i
		if i >= 2 {
			// From record 2 on, timestamps shift back one second, so the file's duration stays honest.
			offset = i - 1
		}
		rec := mesgdef.NewRecord(nil)
		rec.Timestamp = timeCreated.Add(time.Duration(offset) * time.Second)
		rec.Power = uint16(150 + i%50)
		rec.HeartRate = uint8(120 + i%30)
		messages = append(messages, rec.ToMesg(nil))
	}

	endTime := timeCreated.Add(time.Duration(numRecords-2) * time.Second)
	session := mesgdef.NewSession(nil)
	session.Timestamp = endTime
	session.StartTime = timeCreated
	session.Sport = typedef.SportCycling
	session.TotalElapsedTime = uint32((numRecords - 1) * 1000)
	session.TotalTimerTime = uint32((numRecords - 1) * 1000)
	session.AvgPower = 180
	session.MaxPower = 300
	session.AvgHeartRate = 140
	session.MaxHeartRate = 175
	messages = append(messages, session.ToMesg(nil), activityMesg(endTime, session.TotalTimerTime))
	return encode(messages)
}

func fileIDMesg(serialNumber uint32, timeCreated time.Time) proto.Message {
	fileID := mesgdef.NewFileId(nil)
	fileID.Type = typedef.FileActivity
	fileID.Manufacturer = typedef.ManufacturerDevelopment
	fileID.Product = 1
	fileID.SerialNumber = serialNumber
	fileID.TimeCreated = timeCreated
	return fileID.ToMesg(nil)
}

func activityMesg(endTime time.Time, totalTimerTime uint32) proto.Message {
	activity := mesgdef.NewActivity(nil)
	activity.Timestamp = endTime
	activity.TotalTimerTime = totalTimerTime
	activity.NumSessions = 1
	activity.Type = typedef.ActivityManual
	return activity.ToMesg(nil)
}

func encode(messages []proto.Message) []byte {
	var buf bytes.Buffer
	enc := encoder.New(&buf)
	if err := enc.Encode(&proto.FIT{Messages: messages}); err != nil {
		panic("fitfixture: encode failed: " + err.Error())
	}
	return buf.Bytes()
}
