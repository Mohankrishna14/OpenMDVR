package jt808server

import (
	"encoding/binary"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
)

func dsmBody(alarmID uint32, flag, typ byte) []byte {
	b := make([]byte, 28)
	d := make([]byte, 47)
	binary.BigEndian.PutUint32(d[0:4], alarmID)
	d[4], d[5], d[6] = flag, typ, 2
	d[12] = 40
	copy(d[23:29], []byte{0x26, 0x10, 0x29, 0x09, 0x30, 0x15})
	copy(d[31:38], "MC20201")
	d[45] = 1
	b = append(b, 0x65, byte(len(d)))
	return append(b, d...)
}

func TestNewJSATLAlarmsDedupAndEnd(t *testing.T) {
	dev := uuid.New()
	if got := newJSATLAlarms(dev, "t", dsmBody(1, 1, 0x02)); len(got) != 1 {
		t.Fatalf("first report: %d alarms", len(got))
	}
	if got := newJSATLAlarms(dev, "t", dsmBody(1, 1, 0x02)); len(got) != 0 {
		t.Fatal("repeat of the same alarm must be ignored")
	}
	if got := newJSATLAlarms(dev, "t", dsmBody(1, 2, 0x02)); len(got) != 0 {
		t.Fatal("end flag must not create an alarm")
	}
	if got := newJSATLAlarms(dev, "t", dsmBody(2, 1, 0x02)); len(got) != 1 {
		t.Fatal("a new alarm id is a new alarm")
	}
	if got := newJSATLAlarms(uuid.New(), "t", dsmBody(1, 1, 0x02)); len(got) != 1 {
		t.Fatal("other device, same ids: new alarm")
	}
}

func TestForgetAllowsResend(t *testing.T) {
	dev := uuid.New()
	as := newJSATLAlarms(dev, "t", dsmBody(9, 1, 0x01))
	forgetJSATL(dev, as)
	if got := newJSATLAlarms(dev, "t", dsmBody(9, 1, 0x01)); len(got) != 1 {
		t.Fatal("after a failed write the resend must be accepted")
	}
}

func TestMalformedItemIsIgnored(t *testing.T) {
	b := dsmBody(3, 1, 0x01)
	if got := newJSATLAlarms(uuid.New(), "t", b[:len(b)-5]); len(got) != 0 {
		t.Fatal("truncated item must yield nothing")
	}
}

func TestDetailsJSON(t *testing.T) {
	as := newJSATLAlarms(uuid.New(), "t", dsmBody(4, 1, 0x02))
	var m map[string]any
	if err := json.Unmarshal([]byte(jsatlDetails(as[0])), &m); err != nil {
		t.Fatal(err)
	}
	if m["system"] != "dms" || m["speed_kmh"].(float64) != 40 || m["source"] != "jsatl" {
		t.Fatalf("%v", m)
	}
}

func TestSuppressRepeatedAlarms(t *testing.T) {
	dev := uuid.New()
	sos := []alarmEvent{{alarmType: "emergency", severity: "critical"}}
	if got := suppressRepeatedAlarms(dev, sos); len(got) != 1 {
		t.Fatal("first emergency must be recorded")
	}
	for i := 0; i < 5; i++ {
		if got := suppressRepeatedAlarms(dev, sos); len(got) != 0 {
			t.Fatalf("repeat %d of a continuous alarm must be suppressed", i)
		}
	}
	if got := suppressRepeatedAlarms(uuid.New(), sos); len(got) != 1 {
		t.Fatal("another device is independent")
	}
	other := []alarmEvent{{alarmType: "over_speed", severity: "warning"}}
	if got := suppressRepeatedAlarms(dev, other); len(got) != 1 {
		t.Fatal("a different alarm type is a new alarm")
	}
	// the condition cleared for longer than the quiet period, then came back
	basicSeen.Lock()
	basicSeen.m[dev.String()+"/emergency"] = time.Now().Add(-2 * repeatQuiet)
	basicSeen.Unlock()
	if got := suppressRepeatedAlarms(dev, sos); len(got) != 1 {
		t.Fatal("an alarm that returns after being absent must be recorded again")
	}
}

func TestDeviceOffsetApplies(t *testing.T) {
	defer SetDeviceUTCOffsetMinutes(480)
	b := dsmBody(77, 1, 0x02) // item time 26-10-29 09:30:15 in the device zone
	SetDeviceUTCOffsetMinutes(330)
	as := newJSATLAlarms(uuid.New(), "t", b)
	want := time.Date(2026, 10, 29, 4, 0, 15, 0, time.UTC) // 09:30:15 IST
	if len(as) != 1 || !as[0].Time.Equal(want) {
		t.Fatalf("got %v want %v", as, want)
	}
}
