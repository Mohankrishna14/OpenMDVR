// Package jsatl implements the parts of the Jiangsu group standard
// T/JSATL 12-2017 ("active safety intelligent prevention and control system",
// the so called "Su-biao" extension of JT/T 808-2013) that OpenMDVR needs to
// show ADAS/DSM alarm evidence in the dashboard:
//
//   - the extended additional information of a 0x0200 location report
//     (ID 0x64 = ADAS alarm, ID 0x65 = DSM driver-monitoring alarm), Tables
//     4-14 .. 4-17 of the standard;
//   - the alarm attachment upload instruction 0x9208 (Table 4-21).
//
// It deliberately depends on the Go standard library only and shares no code
// with the third-party JT808 codec used by the rest of the server: the byte
// layouts below were written straight from the standard so they can be
// tested independently (see jsatl_test.go and the Python simulator in
// device-server/testclient).
package jsatl

import (
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

// Additional-information IDs of a 0x0200 report defined by the standard.
const (
	InfoADAS = 0x64
	InfoDSM  = 0x65
)

// MsgUploadInstruction is the ID of the "alarm attachment upload instruction"
// message the platform sends to the terminal (Table 4-21).
const MsgUploadInstruction uint16 = 0x9208

// alarmInfoLen is the fixed length of both the ADAS (Table 4-15) and the DSM
// (Table 4-17) additional information: 31 bytes of alarm data plus the
// 16-byte alarm identification number (Table 4-16).
const alarmInfoLen = 47

// baseBodyLen is the length of the mandatory part of a 0x0200 body (alarm
// flags, status, latitude, longitude, altitude, speed, direction, time); the
// additional information items follow it.
const baseBodyLen = 28

// AlarmSign is the 16-byte "alarm identification number" (Table 4-16). The
// terminal builds it; the platform must echo it unchanged in 0x9208 and the
// terminal repeats it in 0x1210, which is how an upload is tied to an alarm.
type AlarmSign struct {
	TerminalID  string    // 7 bytes, upper case letters and digits
	Time        time.Time // device time (GMT+8)
	Serial      uint8     // serial number of the alarm at the same instant
	Attachments uint8     // number of attachments the terminal will upload
	Raw         [16]byte  // exact bytes as sent by the terminal
}

// AlarmInfo is one decoded ADAS or DSM alarm of a 0x0200 report.
type AlarmInfo struct {
	System string // "adas" or "dms"

	AlarmID uint32 // sequence number of the alarm (not unique per type)
	Flag    uint8  // 0 = n/a, 1 = start, 2 = end
	Type    uint8  // alarm/event type, meaning depends on System
	Level   uint8  // 1 or 2

	// ADAS only (valid for specific alarm types, see the standard).
	FrontSpeedKmh uint8
	FrontDistance uint8 // 100 ms units
	DeviationType uint8
	RoadSignType  uint8
	RoadSignData  uint8
	// DSM only: 1..10, valid when Type is fatigue.
	FatigueLevel uint8

	SpeedKmh    uint8
	AltitudeM   uint16
	Latitude    float64
	Longitude   float64
	Time        time.Time // UTC, converted from the device's GMT+8
	VehicleBits uint16
	Sign        AlarmSign
}

// Name returns the alarm_type string stored in the alarms table.
func (a AlarmInfo) Name() string {
	if a.System == "adas" {
		switch a.Type {
		case 0x01:
			return "adas_forward_collision"
		case 0x02:
			return "adas_lane_departure"
		case 0x03:
			return "adas_vehicle_too_close"
		case 0x04:
			return "adas_pedestrian_collision"
		case 0x05:
			return "adas_frequent_lane_change"
		case 0x06:
			return "adas_road_sign_out_of_limit"
		case 0x07:
			return "adas_obstacle"
		case 0x10:
			return "adas_road_sign_recognition"
		case 0x11:
			return "adas_active_capture"
		}
		return fmt.Sprintf("adas_event_0x%02x", a.Type)
	}
	switch a.Type {
	case 0x01:
		return "dms_fatigue"
	case 0x02:
		return "dms_phone_call"
	case 0x03:
		return "dms_smoking"
	case 0x04:
		return "dms_distracted"
	case 0x05:
		return "dms_driver_abnormal"
	case 0x10:
		return "dms_auto_capture"
	case 0x11:
		return "dms_driver_change"
	}
	return fmt.Sprintf("dms_event_0x%02x", a.Type)
}

// Severity maps the standard's level to the alarm_severity enum of the
// database: level 2 is critical, level 1 a warning, and plain events
// (capture, road sign recognition, driver change) are informational.
func (a AlarmInfo) Severity() string {
	switch a.Name() {
	case "adas_road_sign_recognition", "adas_active_capture", "dms_auto_capture", "dms_driver_change":
		return "info"
	}
	if a.Level >= 2 {
		return "critical"
	}
	return "warning"
}

// IsEnd reports whether this report only closes an alarm that was announced
// earlier with a start flag (the platform must not create a second alarm).
func (a AlarmInfo) IsEnd() bool { return a.Flag == 0x02 }

// ParseAlarms extracts every ADAS/DSM alarm found in the additional
// information of a 0x0200 body (the body, not the whole frame). Items with
// other IDs are skipped. A malformed item is reported through the returned
// error together with the alarms decoded before it; the caller may still use
// those.
func ParseAlarms(body []byte) ([]AlarmInfo, error) {
	if len(body) < baseBodyLen {
		return nil, errors.New("jsatl: 0x0200 body shorter than the mandatory part")
	}
	var out []AlarmInfo
	pos := baseBodyLen
	for pos+2 <= len(body) {
		id, n := body[pos], int(body[pos+1])
		pos += 2
		if pos+n > len(body) {
			return out, fmt.Errorf("jsatl: additional info 0x%02x declares %d bytes, only %d left", id, n, len(body)-pos)
		}
		data := body[pos : pos+n]
		pos += n
		if id != InfoADAS && id != InfoDSM {
			continue
		}
		a, err := parseAlarmInfo(id, data)
		if err != nil {
			return out, err
		}
		out = append(out, a)
	}
	return out, nil
}

func parseAlarmInfo(id byte, d []byte) (AlarmInfo, error) {
	if len(d) < alarmInfoLen {
		return AlarmInfo{}, fmt.Errorf("jsatl: additional info 0x%02x is %d bytes, need %d", id, len(d), alarmInfoLen)
	}
	a := AlarmInfo{
		AlarmID:     binary.BigEndian.Uint32(d[0:4]),
		Flag:        d[4],
		Type:        d[5],
		Level:       d[6],
		SpeedKmh:    d[12],
		AltitudeM:   binary.BigEndian.Uint16(d[13:15]),
		VehicleBits: binary.BigEndian.Uint16(d[29:31]),
	}
	if id == InfoADAS {
		a.System = "adas"
		a.FrontSpeedKmh = d[7]
		a.FrontDistance = d[8]
		a.DeviationType = d[9]
		a.RoadSignType = d[10]
		a.RoadSignData = d[11]
	} else {
		a.System = "dms"
		a.FatigueLevel = d[7]
	}
	a.Latitude = float64(binary.BigEndian.Uint32(d[15:19])) / 1e6
	a.Longitude = float64(binary.BigEndian.Uint32(d[19:23])) / 1e6
	// Bit 2 / bit 3 of the vehicle status word are not used here: the
	// alarm item carries no hemisphere flags, the location report does.
	if t, err := bcdTime(d[23:29]); err == nil {
		a.Time = t
	}
	copy(a.Sign.Raw[:], d[31:47])
	a.Sign.TerminalID = trimTerminalID(d[31:38])
	if t, err := bcdTime(d[38:44]); err == nil {
		a.Sign.Time = t
	}
	a.Sign.Serial = d[44]
	a.Sign.Attachments = d[45]
	return a, nil
}

func trimTerminalID(b []byte) string {
	n := len(b)
	for n > 0 && b[n-1] == 0 {
		n--
	}
	return string(b[:n])
}

// gmt8 is the fixed time zone of every time field of the standard.
var gmt8 = time.FixedZone("GMT+8", 8*60*60)

// deviceZone is the zone the terminal's clock fields are really in. The
// standard says GMT+8, but some cameras (e.g. the MC202 sold outside China)
// send their configured local time instead; SetDeviceOffset lets the server
// follow. Call it once at start-up, before any parsing.
var deviceZone = gmt8

// SetDeviceOffset sets the UTC offset, in minutes, of the terminal clock.
func SetDeviceOffset(minutes int) {
	deviceZone = time.FixedZone("device", minutes*60)
}

// bcdTime decodes YY-MM-DD-hh-mm-ss in BCD, in the device zone, to UTC.
func bcdTime(b []byte) (time.Time, error) {
	if len(b) != 6 {
		return time.Time{}, errors.New("jsatl: BCD time needs 6 bytes")
	}
	v := make([]int, 6)
	for i, c := range b {
		hi, lo := int(c>>4), int(c&0x0f)
		if hi > 9 || lo > 9 {
			return time.Time{}, errors.New("jsatl: invalid BCD digit")
		}
		v[i] = hi*10 + lo
	}
	t := time.Date(2000+v[0], time.Month(v[1]), v[2], v[3], v[4], v[5], 0, deviceZone)
	if t.Year() != 2000+v[0] || int(t.Month()) != v[1] || t.Day() != v[2] {
		return time.Time{}, errors.New("jsatl: BCD time out of range")
	}
	return t.UTC(), nil
}

// UploadInstruction builds the body of message 0x9208 (Table 4-21): it tells
// the terminal where to connect to upload the attachments of one alarm.
//
//	0      BYTE      length k of the server address
//	1      STRING    server address (IP)
//	1+k    WORD      TCP port
//	3+k    WORD      UDP port (0: TCP only)
//	5+k    BYTE[16]  alarm identification number, as received
//	21+k   BYTE[32]  alarm number, assigned by the platform
//	53+k   BYTE[16]  reserved
//
// alarmNumber must be exactly 32 bytes; the server uses the 32 hexadecimal
// characters of the alarm's UUID, which is also how it recognises the upload
// later.
func UploadInstruction(host string, tcpPort uint16, sign [16]byte, alarmNumber [32]byte) ([]byte, error) {
	if len(host) == 0 || len(host) > 255 {
		return nil, errors.New("jsatl: attachment server address must be 1..255 bytes")
	}
	k := len(host)
	b := make([]byte, 0, 1+k+4+16+32+16)
	b = append(b, byte(k))
	b = append(b, host...)
	b = binary.BigEndian.AppendUint16(b, tcpPort)
	b = binary.BigEndian.AppendUint16(b, 0)
	b = append(b, sign[:]...)
	b = append(b, alarmNumber[:]...)
	b = append(b, make([]byte, 16)...)
	return b, nil
}
