-- 0056_alarm_media.sql
--
-- Photos / audio / video recorded by a terminal around an alarm and uploaded
-- to the platform's alarm attachment server (JT/T 808 + T/JSATL 12-2017
-- section 4.6: the ADAS/DSM "Su-biao" cameras). One row per received file.
--
-- The bytes are kept in the database on purpose: a self-hosted install has no
-- object storage (R2) configured, and the files are small (a snapshot is some
-- tens of KB, a short clip a few MB; the device server refuses anything over
-- ALARM_MEDIA_MAX_BYTES). Deployments with a lot of video can move `data` to
-- object storage later without changing the API, which only ever returns
-- /alarms/{id}/media/{media_id}/content.
--
-- alarm_id/alarm_time carry NO foreign key: alarms is a hypertable and this
-- schema never uses a hypertable as an FK target (same rule as
-- alarm_video_clips, 0040). The device server writes the row right after
-- inserting the alarm itself, and the API checks the alarm through alarms_v
-- (security_barrier + RLS) before reading its media.

CREATE TABLE alarm_media (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id    UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    device_id    UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    alarm_id     UUID NOT NULL,
    alarm_time   TIMESTAMPTZ NOT NULL,
    kind         TEXT NOT NULL CHECK (kind IN ('picture', 'audio', 'video', 'text', 'other')),
    -- File name as sent by the terminal (untrusted: displayed, never used as a
    -- path). <type>_<channel>_<alarm type>_<serial>_<alarm number>.<suffix>
    file_name    TEXT NOT NULL CHECK (char_length(file_name) <= 100),
    content_type TEXT NOT NULL CHECK (char_length(content_type) <= 100),
    size_bytes   INTEGER NOT NULL CHECK (size_bytes >= 0),
    data         BYTEA NOT NULL CHECK (octet_length(data) = size_bytes),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- A terminal that retransmits a file must not create duplicates.
    UNIQUE (alarm_id, file_name)
);

CREATE INDEX alarm_media_tenant_id_idx ON alarm_media (tenant_id);
CREATE INDEX alarm_media_alarm_id_idx ON alarm_media (alarm_id);
CREATE INDEX alarm_media_device_id_idx ON alarm_media (device_id, created_at DESC);

CREATE FUNCTION enforce_alarm_media_tenant_matches_device() RETURNS TRIGGER AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM devices WHERE id = NEW.device_id AND tenant_id = NEW.tenant_id
    ) THEN
        RAISE EXCEPTION 'alarm_media.tenant_id does not match the referenced device''s tenant';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER alarm_media_enforce_tenant_matches_device
    BEFORE INSERT OR UPDATE ON alarm_media
    FOR EACH ROW EXECUTE FUNCTION enforce_alarm_media_tenant_matches_device();

ALTER TABLE alarm_media ENABLE ROW LEVEL SECURITY;
ALTER TABLE alarm_media FORCE ROW LEVEL SECURITY;

CREATE POLICY alarm_media_select ON alarm_media
    FOR SELECT USING (app_bypass_rls() OR tenant_id = app_current_tenant_id());
-- Only the device server (bypass) writes media; the API never inserts.
CREATE POLICY alarm_media_insert ON alarm_media
    FOR INSERT WITH CHECK (app_bypass_rls());
-- No UPDATE / DELETE policy: evidence is immutable (rows disappear only with
-- their tenant or device).

GRANT SELECT, INSERT ON alarm_media TO app_user;

COMMENT ON TABLE alarm_media IS 'Photos/audio/video the terminal uploaded as evidence of an alarm (T/JSATL 12-2017 attachment server). Written only by the device server.';
