// Package alarmmedia ties the pieces of the alarm evidence flow together:
//
//  1. jt808server records an ADAS/DSM alarm and calls RequestEvidence;
//  2. RequestEvidence remembers the alarm in the attachment registry and sends
//     the terminal a 0x9208 telling it where to upload its photos/video;
//  3. internal/attachment receives the upload and calls Save, which stores the
//     file in alarm_media for the dashboard.
package alarmmedia

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"log"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/openmdvr/openmdvr/device-server/internal/attachment"
	"github.com/openmdvr/openmdvr/device-server/internal/db"
	"github.com/openmdvr/openmdvr/device-server/internal/jsatl"
	"github.com/openmdvr/openmdvr/device-server/internal/session"
)

// Config of the service.
type Config struct {
	// PublicHost / PublicPort: where the terminal must connect to upload
	// (reachable from the terminal's own network, like the JT1078 address).
	PublicHost string
	PublicPort uint16
	// Window is how long after the instruction an upload is accepted.
	Window time.Duration
}

// Service implements jt808server.EvidenceRequester and attachment.Store.
type Service struct {
	pool *pgxpool.Pool
	reg  *attachment.MemoryRegistry
	cfg  Config
}

// New creates the service; reg must be the registry given to attachment.New.
func New(pool *pgxpool.Pool, reg *attachment.MemoryRegistry, cfg Config) *Service {
	if cfg.Window <= 0 {
		cfg.Window = 15 * time.Minute
	}
	return &Service{pool: pool, reg: reg, cfg: cfg}
}

type ref struct {
	tenantID, deviceID, alarmID uuid.UUID
	alarmTime                   time.Time
}

// AlarmNumber is the 32 byte number the platform assigns to an alarm: the
// 32 hex digits of its UUID.
func AlarmNumber(id uuid.UUID) [32]byte {
	var n [32]byte
	hex.Encode(n[:], id[:])
	return n
}

// RequestEvidence implements jt808server.EvidenceRequester. It never blocks
// the connection loop for long and never fails the location report: problems
// are logged.
func (s *Service) RequestEvidence(_ context.Context, sess *session.Session, alarmID uuid.UUID, alarmTime time.Time, a jsatl.AlarmInfo) {
	if a.Sign.Attachments == 0 {
		return // nothing to upload (alarm without media configured on the camera)
	}
	num := AlarmNumber(alarmID)
	s.reg.Add(attachment.Expectation{
		AlarmNumber: string(num[:]),
		Phone:       sess.TerminalID,
		Ref:         ref{tenantID: sess.TenantID, deviceID: sess.DeviceID, alarmID: alarmID, alarmTime: alarmTime},
		Expires:     time.Now().Add(s.cfg.Window),
	})
	body, err := jsatl.UploadInstruction(s.cfg.PublicHost, s.cfg.PublicPort, a.Sign.Raw, num)
	if err != nil {
		log.Printf("alarmmedia: building 0x9208 for alarm %s: %v", alarmID, err)
		return
	}
	if err := sess.SendActive(jsatl.MsgUploadInstruction, body, 5*time.Second); err != nil {
		log.Printf("alarmmedia: sending 0x9208 to terminal=%s: %v", sess.TerminalID, err)
		return
	}
	log.Printf("alarmmedia: asked terminal=%s to upload %d attachment(s) of alarm %s to %s:%d",
		sess.TerminalID, a.Sign.Attachments, alarmID, s.cfg.PublicHost, s.cfg.PublicPort)
}

// Save implements attachment.Store.
func (s *Service) Save(ctx context.Context, e attachment.Expectation, f attachment.File) error {
	r, ok := e.Ref.(ref)
	if !ok {
		return fmt.Errorf("alarmmedia: unexpected registry entry")
	}
	kind := kindName(f.Type)
	ctype := contentType(f.Name, f.Type, f.Data)
	name := path.Base(strings.ReplaceAll(f.Name, "\\", "/"))
	if len(name) > 100 {
		name = name[len(name)-100:]
	}
	err := db.WithBypass(ctx, s.pool, func(ctx context.Context, tx pgx.Tx) error {
		return db.InsertAlarmMedia(ctx, tx, r.tenantID, r.deviceID, r.alarmID, r.alarmTime, kind, name, ctype, f.Data)
	})
	if err != nil {
		return err
	}
	log.Printf("alarmmedia: stored %s (%s, %d bytes) for alarm %s", name, kind, len(f.Data), r.alarmID)
	return nil
}

func kindName(t byte) string {
	switch t {
	case attachment.FilePicture:
		return "picture"
	case attachment.FileAudio:
		return "audio"
	case attachment.FileVideo:
		return "video"
	case attachment.FileText:
		return "text"
	}
	return "other"
}

// contentType prefers what the bytes say over what the name or the terminal
// claims: the API serves this value back to browsers.
func contentType(name string, t byte, data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff}):
		return "image/jpeg"
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case len(data) > 12 && string(data[4:8]) == "ftyp":
		return "video/mp4"
	case bytes.HasPrefix(data, []byte("RIFF")) && len(data) > 12 && string(data[8:12]) == "WAVE":
		return "audio/wav"
	}
	switch t {
	case attachment.FilePicture:
		return "image/jpeg"
	case attachment.FileAudio:
		return "audio/wav"
	case attachment.FileVideo:
		return "video/h264"
	}
	return "application/octet-stream"
}
