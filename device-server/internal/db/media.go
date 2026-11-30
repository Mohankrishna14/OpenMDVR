package db

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// InsertAlarmWithDetails is InsertAlarm plus the JSON `details` of the alarm
// (speed, level, position... as reported by the terminal). detailsJSON must be
// valid JSON text or empty (stored as NULL).
func InsertAlarmWithDetails(ctx context.Context, tx pgx.Tx, tenantID, deviceID uuid.UUID, t time.Time, alarmType, severity, detailsJSON string) (uuid.UUID, error) {
	if err := requireDurableCommit(ctx, tx); err != nil {
		return uuid.Nil, err
	}
	var details *string
	if detailsJSON != "" {
		details = &detailsJSON
	}
	var id uuid.UUID
	err := tx.QueryRow(ctx,
		`SELECT insert_alarm($1, $2, $3, $4, $5::alarm_severity, $6::jsonb, NULL)`,
		tenantID, deviceID, t, alarmType, severity, details,
	).Scan(&id)
	if err != nil {
		return uuid.Nil, fmt.Errorf("db: insert_alarm (%s): %w", alarmType, err)
	}
	return id, nil
}

// InsertAlarmMedia stores one file the terminal uploaded as evidence of an
// alarm (migration 0056). A retransmitted file (same alarm and name) is
// ignored, so the call is idempotent. It must run inside WithBypass: only the
// device server writes this table.
func InsertAlarmMedia(ctx context.Context, tx pgx.Tx, tenantID, deviceID, alarmID uuid.UUID, alarmTime time.Time, kind, fileName, contentType string, data []byte) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO alarm_media (tenant_id, device_id, alarm_id, alarm_time, kind, file_name, content_type, size_bytes, data)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (alarm_id, file_name) DO NOTHING`,
		tenantID, deviceID, alarmID, alarmTime, kind, fileName, contentType, len(data), data)
	if err != nil {
		return fmt.Errorf("db: insert alarm_media (%s): %w", fileName, err)
	}
	return nil
}
