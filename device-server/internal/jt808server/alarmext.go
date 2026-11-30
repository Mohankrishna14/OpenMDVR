package jt808server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/openmdvr/openmdvr/device-server/internal/db"
	"github.com/openmdvr/openmdvr/device-server/internal/jsatl"
	"github.com/openmdvr/openmdvr/device-server/internal/session"
)

// This file adds the T/JSATL 12-2017 ("Su-biao") ADAS/DSM alarms that
// cameras such as the HL Technologies M09-A / MC202 put in the additional
// information of a 0x0200 report (IDs 0x64 / 0x65), and the request for their
// photo / video evidence.
//
// The go-jt808 library does not decode those two items, so internal/jsatl
// parses the raw body of the same message (jtMsg.Body).

// EvidenceRequester is told about every NEW ADAS/DSM alarm once it is
// committed in the database, and asks the terminal to upload its attachments.
// It is optional: without one, alarms are still recorded.
type EvidenceRequester interface {
	RequestEvidence(ctx context.Context, sess *session.Session, alarmID uuid.UUID, alarmTime time.Time, a jsatl.AlarmInfo)
}

type requesterBox struct{ r EvidenceRequester }

var evidenceRequester atomic.Pointer[requesterBox]

// SetEvidenceRequester installs the requester. A package level setter keeps the
// connection loop signatures unchanged; it is called once from main, before
// the server starts accepting.
func SetEvidenceRequester(r EvidenceRequester) {
	evidenceRequester.Store(&requesterBox{r: r})
}

func currentRequester() EvidenceRequester {
	if b := evidenceRequester.Load(); b != nil {
		return b.r
	}
	return nil
}

// A terminal may repeat the alarm item in several consecutive reports while
// the event lasts; only the first one becomes an alarm.
const jsatlDedupWindow = 2 * time.Minute

var jsatlSeen = struct {
	sync.Mutex
	m map[string]time.Time
}{m: map[string]time.Time{}}

func firstSighting(deviceID uuid.UUID, a jsatl.AlarmInfo) bool {
	key := fmt.Sprintf("%s/%s/%d/%d", deviceID, a.System, a.Type, a.AlarmID)
	now := time.Now()
	jsatlSeen.Lock()
	defer jsatlSeen.Unlock()
	if len(jsatlSeen.m) > 4096 {
		for k, t := range jsatlSeen.m {
			if now.Sub(t) > jsatlDedupWindow {
				delete(jsatlSeen.m, k)
			}
		}
	}
	if t, ok := jsatlSeen.m[key]; ok && now.Sub(t) < jsatlDedupWindow {
		return false
	}
	jsatlSeen.m[key] = now
	return true
}

// forgetJSATL undoes firstSighting for alarms whose database write failed.
func forgetJSATL(deviceID uuid.UUID, as []jsatl.AlarmInfo) {
	jsatlSeen.Lock()
	defer jsatlSeen.Unlock()
	for _, a := range as {
		delete(jsatlSeen.m, fmt.Sprintf("%s/%s/%d/%d", deviceID, a.System, a.Type, a.AlarmID))
	}
}

// newJSATLAlarms returns the ADAS/DSM alarms of a 0x0200 body that must be
// recorded: not the "end" markers of an alarm already announced, and not
// repetitions inside the dedup window. A malformed item is logged and ignored
// (the rest of the report is still processed by the caller).
func newJSATLAlarms(deviceID uuid.UUID, terminalID string, body []byte) []jsatl.AlarmInfo {
	all, err := jsatl.ParseAlarms(body)
	if err != nil {
		log.Printf("jt808: ADAS/DSM item of terminal=%s ignored: %v", terminalID, err)
	}
	var out []jsatl.AlarmInfo
	for _, a := range all {
		if a.IsEnd() || !firstSighting(deviceID, a) {
			continue
		}
		out = append(out, a)
	}
	return out
}

// jsatlDetails is the JSON stored in alarms.details.
func jsatlDetails(a jsatl.AlarmInfo) string {
	d := map[string]any{
		"source":          "jsatl",
		"system":          a.System,
		"device_alarm_id": a.AlarmID,
		"level":           a.Level,
		"speed_kmh":       a.SpeedKmh,
		"attachments":     a.Sign.Attachments,
	}
	if a.Latitude != 0 || a.Longitude != 0 {
		d["lat"], d["lon"] = a.Latitude, a.Longitude
	}
	if a.System == "dms" && a.FatigueLevel > 0 {
		d["fatigue_level"] = a.FatigueLevel
	}
	if a.System == "adas" && a.FrontDistance > 0 {
		d["front_distance_100ms"] = a.FrontDistance
	}
	b, err := json.Marshal(d)
	if err != nil {
		return ""
	}
	return string(b)
}

type recordedJSATL struct {
	id   uuid.UUID
	info jsatl.AlarmInfo
}

// recordJSATLOnly is the fallback for a 0x0200 that go-jt808 could not parse:
// the ADAS/DSM alarms found in the raw body are still stored (without a
// position, timestamped with the alarm's own time or, failing that, now) and
// their evidence requested. It reports whether it handled the message.
func recordJSATLOnly(ctx context.Context, pool *pgxpool.Pool, sess *session.Session, body []byte) bool {
	if !sess.Authenticated {
		return false
	}
	as := newJSATLAlarms(sess.DeviceID, sess.TerminalID, body)
	if len(as) == 0 {
		return false
	}
	times := make([]time.Time, len(as))
	var recorded []recordedJSATL
	err := db.WithBypass(ctx, pool, func(ctx context.Context, tx pgx.Tx) error {
		recorded = recorded[:0]
		for i, a := range as {
			times[i] = a.Time
			if times[i].IsZero() || time.Since(times[i]) > 24*time.Hour || time.Until(times[i]) > time.Hour {
				times[i] = time.Now().UTC()
			}
			id, err := db.InsertAlarmWithDetails(ctx, tx, sess.TenantID, sess.DeviceID, times[i], a.Name(), a.Severity(), jsatlDetails(a))
			if err != nil {
				return err
			}
			recorded = append(recorded, recordedJSATL{id: id, info: a})
		}
		return nil
	})
	if err != nil {
		log.Printf("jt808: storing ADAS/DSM alarms of terminal=%s: %v", sess.TerminalID, err)
		forgetJSATL(sess.DeviceID, as)
		return false
	}
	if req := currentRequester(); req != nil {
		for i, r := range recorded {
			req.RequestEvidence(ctx, sess, r.id, times[i], r.info)
		}
	}
	return true
}

// SetDeviceUTCOffsetMinutes tells the server which UTC offset the terminals'
// clocks use. JT/T 808 says GMT+8 (480, the default), but a camera configured
// for another time zone sends its local time: with 480 every timestamp would
// be wrong by the difference (India: set 330). Call once from main.
func SetDeviceUTCOffsetMinutes(minutes int) {
	cstOffset = time.FixedZone("CST", minutes*60)
	jsatl.SetDeviceOffset(minutes)
}

// A condition that stays active (e.g. the SOS input, an overspeed) is
// repeated by the terminal in every report -- one every 20 s here -- but it is
// ONE event. A given alarm type of a device is recorded again only after it
// has been absent from the reports for repeatQuiet.
const repeatQuiet = 90 * time.Second

var basicSeen = struct {
	sync.Mutex
	m map[string]time.Time
}{m: map[string]time.Time{}}

func suppressRepeatedAlarms(deviceID uuid.UUID, in []alarmEvent) []alarmEvent {
	now := time.Now()
	basicSeen.Lock()
	defer basicSeen.Unlock()
	if len(basicSeen.m) > 4096 {
		for k, t := range basicSeen.m {
			if now.Sub(t) > repeatQuiet {
				delete(basicSeen.m, k)
			}
		}
	}
	var out []alarmEvent
	for _, a := range in {
		key := deviceID.String() + "/" + a.alarmType
		last, seen := basicSeen.m[key]
		basicSeen.m[key] = now // keeps a continuous condition "active"
		if seen && now.Sub(last) < repeatQuiet {
			continue
		}
		out = append(out, a)
	}
	return out
}
