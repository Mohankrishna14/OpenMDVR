package jsatl

import (
	"bytes"
	"encoding/binary"
	"testing"
	"time"
)

// base0200 returns a mandatory 0x0200 body (28 bytes) with the given time.
func base0200() []byte {
	b := make([]byte, 28)
	binary.BigEndian.PutUint32(b[8:12], 22_000_000)
	binary.BigEndian.PutUint32(b[12:16], 114_000_000)
	copy(b[22:28], []byte{0x26, 0x10, 0x29, 0x09, 0x30, 0x15})
	return b
}

// alarmItem builds the 47 bytes of an ADAS/DSM additional info.
func alarmItem(typ, level, flag byte, att byte) []byte {
	d := make([]byte, 47)
	binary.BigEndian.PutUint32(d[0:4], 7)
	d[4], d[5], d[6] = flag, typ, level
	d[12] = 42
	binary.BigEndian.PutUint16(d[13:15], 35)
	binary.BigEndian.PutUint32(d[15:19], 22_543_210)
	binary.BigEndian.PutUint32(d[19:23], 114_054_321)
	copy(d[23:29], []byte{0x26, 0x10, 0x29, 0x09, 0x30, 0x15})
	copy(d[31:38], "MC20201")
	copy(d[38:44], []byte{0x26, 0x10, 0x29, 0x09, 0x30, 0x15})
	d[44], d[45] = 3, att
	return d
}

func withItem(body []byte, id byte, d []byte) []byte {
	body = append(body, id, byte(len(d)))
	return append(body, d...)
}

func TestParseAlarms(t *testing.T) {
	body := withItem(base0200(), 0x01, []byte{0, 0, 0, 9}) // unrelated item
	body = withItem(body, InfoADAS, alarmItem(0x02, 2, 1, 4))
	body = withItem(body, InfoDSM, alarmItem(0x02, 1, 1, 2))

	al, err := ParseAlarms(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(al) != 2 {
		t.Fatalf("got %d alarms", len(al))
	}
	a := al[0]
	if a.System != "adas" || a.Name() != "adas_lane_departure" || a.Severity() != "critical" {
		t.Errorf("adas: %+v", a)
	}
	if al[1].Name() != "dms_phone_call" || al[1].Severity() != "warning" {
		t.Errorf("dms: %+v", al[1])
	}
	if a.AlarmID != 7 || a.SpeedKmh != 42 || a.AltitudeM != 35 {
		t.Errorf("scalars: %+v", a)
	}
	if a.Latitude != 22.54321 || a.Longitude != 114.054321 {
		t.Errorf("position %v %v", a.Latitude, a.Longitude)
	}
	// 26-10-29 09:30:15 GMT+8 == 01:30:15 UTC
	want := time.Date(2026, 10, 29, 1, 30, 15, 0, time.UTC)
	if !a.Time.Equal(want) || !a.Sign.Time.Equal(want) {
		t.Errorf("time %v / %v want %v", a.Time, a.Sign.Time, want)
	}
	if a.Sign.TerminalID != "MC20201" || a.Sign.Serial != 3 || a.Sign.Attachments != 4 {
		t.Errorf("sign %+v", a.Sign)
	}
	if !bytes.Equal(a.Sign.Raw[:7], []byte("MC20201")) {
		t.Errorf("raw sign %x", a.Sign.Raw)
	}
}

func TestParseAlarmsEdgeCases(t *testing.T) {
	if _, err := ParseAlarms(make([]byte, 10)); err == nil {
		t.Error("short body must fail")
	}
	// no extras
	if al, err := ParseAlarms(base0200()); err != nil || len(al) != 0 {
		t.Errorf("no extras: %v %v", al, err)
	}
	// truncated item
	body := withItem(base0200(), InfoADAS, alarmItem(1, 1, 1, 0))
	if _, err := ParseAlarms(body[:len(body)-3]); err == nil {
		t.Error("truncated item must fail")
	}
	// too short alarm item
	body = withItem(base0200(), InfoDSM, make([]byte, 10))
	if _, err := ParseAlarms(body); err == nil {
		t.Error("short alarm item must fail")
	}
	// end flag
	body = withItem(base0200(), InfoDSM, alarmItem(1, 1, 2, 0))
	al, _ := ParseAlarms(body)
	if len(al) != 1 || !al[0].IsEnd() {
		t.Error("end flag")
	}
}

func TestInfoSeverityAndUnknownNames(t *testing.T) {
	a := AlarmInfo{System: "dms", Type: 0x10, Level: 2}
	if a.Name() != "dms_auto_capture" || a.Severity() != "info" {
		t.Error(a.Name(), a.Severity())
	}
	if (AlarmInfo{System: "adas", Type: 0x7f}).Name() != "adas_event_0x7f" {
		t.Error("unknown adas")
	}
}

func TestBCDTimeRejectsGarbage(t *testing.T) {
	for _, b := range [][]byte{
		{0x26, 0x13, 0x01, 0, 0, 0}, // month 13
		{0x26, 0x02, 0x31, 0, 0, 0}, // 31 Feb
		{0x2a, 0x01, 0x01, 0, 0, 0}, // not BCD
		{0x26, 0x01, 0x01, 0, 0},    // short
	} {
		if _, err := bcdTime(b); err == nil {
			t.Errorf("%x accepted", b)
		}
	}
}

func TestUploadInstruction(t *testing.T) {
	var sign [16]byte
	copy(sign[:], "MC20201")
	var num [32]byte
	copy(num[:], "0123456789abcdef0123456789abcdef")
	b, err := UploadInstruction("203.110.95.85", 8890, sign, num)
	if err != nil {
		t.Fatal(err)
	}
	k := len("203.110.95.85")
	if len(b) != 1+k+4+16+32+16 {
		t.Fatalf("len %d", len(b))
	}
	if int(b[0]) != k || string(b[1:1+k]) != "203.110.95.85" {
		t.Error("address")
	}
	if binary.BigEndian.Uint16(b[1+k:]) != 8890 || binary.BigEndian.Uint16(b[3+k:]) != 0 {
		t.Error("ports")
	}
	if !bytes.Equal(b[5+k:21+k], sign[:]) || !bytes.Equal(b[21+k:53+k], num[:]) {
		t.Error("sign/number")
	}
	if _, err := UploadInstruction("", 1, sign, num); err == nil {
		t.Error("empty host accepted")
	}
}
