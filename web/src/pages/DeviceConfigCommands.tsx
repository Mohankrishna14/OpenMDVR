import { useEffect, useState } from "react";
import { useParams, useSearchParams, Link } from "react-router-dom";
import { useTranslation } from "react-i18next";
import {
  api,
  ApiError,
  type DeviceConfigCommand,
  type DeviceConfigCommandKey,
  type DeviceConfigCommandStatus,
} from "../lib/api";
import { useAuth } from "../lib/auth";
import { Alert, Badge, Button, Card, CardTitle, EmptyState, Field, Input, PageContainer, PageHeader, Pagination, Select, type BadgeTone } from "../components/ui";

// GT06 CONFIGURATION commands -- see api/app/gt06_config_commands.py for the
// full catalog. Reachable by the platform ONLY (super_admin/support, see the
// guard in App.tsx) -- the link leading here (Dashboard.tsx, Devices table) is
// also gated by isPlatform, same as "Edit" in that table.
//
// SENDING a command (as opposed to just viewing them) is super_admin ONLY -- see
// canSendCommands below, which mirrors client side the SAME rule the backend
// enforces (require_super_admin in device_config_commands.py). A button the
// backend would reject must never be shown enabled.
//
// The real raw GT06 text is ALWAYS built by the backend
// (app/gt06_config_commands.py) from these parameters -- this form never
// composes or sends free text.

type FieldType = "text" | "number" | "checkbox" | "select";

interface FieldDef {
  key: string;
  label: string;
  type: FieldType;
  options?: { value: string; label: string }[];
  defaultValue?: string;
  placeholder?: string;
}

function opts(...values: string[]): { value: string; label: string }[] {
  return values.map((v) => ({ value: v, label: v }));
}

const COMMAND_LABEL: Record<DeviceConfigCommandKey, string> = {
  corekitsw: "Enable video configuration (COREKITSW)",
  server: "Connection server (SERVER)",
  apn: "Mobile data APN",
  upload_url: "Clip upload URL (UPLOAD)",
  filelist_url: "File list URL (FILELIST)",
  uploadsw: "Automatic upload by alarm type (UPLOADSW)",
  timezone: "Time zone (TIMEZONE)",
  timer: "Report interval with ignition ON (TIMER)",
  anglerep: "Angle report threshold (ANGLEREP)",
  sosalm: "Enable SOS alarm function (SOSALM)",
  mileage: "Enable odometer (MILEAGE)",
  timesync: "Sync time with GPS (TIMESYNC)",
  timer_acc_off: "Report interval with ignition OFF (TIMER1)",
  accrep: "Report ignition changes as an event (ACCREP)",
  crashalm: "Crash alert sensitivity (CRASHALM)",
  rapidacc_sensitivity: "Harsh acceleration sensitivity (RAPIDACC)",
  rapiddec_sensitivity: "Harsh braking sensitivity (RAPIDDEC)",
  rapidturn_sensitivity: "Harsh turning sensitivity (RAPIDTURN)",
  rapidtest: "Aggressive driving thresholds (RAPIDTEST)",
  reboot: "Restart the device (REBOOT)",
  uart: "Wired door/seat-belt sensor (UART)",
  rservice: "RTMP live video destination (RSERVICE)",
  senalm: "Vibration with ignition on (SENALM)",
  recordaudio: "Audio recording (RECORDAUDIO)",
  recordaudio_sub: "Secondary/cabin audio recording (RECORDAUDIO_SUB)",
  volume: "Speaker volume (VOLUME)",
  exdevicesw: "External RFID reader (EXDEVICESW)",
  sensor: "Advanced crash sensitivity config (SENSOR)",
  shock: "Advanced vibration sensitivity config (SHOCK)",
  mile: "Speed unit KPH/MPH (MILE)",
  defense_time: "Defence mode delay after switch-off (DEFENSE_TIME)",
  shutdowntime: "Shutdown delay after ignition OFF (SHUTDOWNTIME)",
  exbatalm: "Low vehicle battery alarm (EXBATALM)",
  fatigue: "Fatigue driving alert (FATIGUE)",
  filter: "Crash event frequency filter (FILTER)",
  collide: "Impact tolerance (COLLIDE)",
  video_capture: "Record a one-off camera clip (Video)",
  picture_capture: "Take a one-off photo (Picture)",
  speed: "Native over-speed alert (SPEED)",
  update_firmware: "Update firmware (UPDATE)",
  wakeup_query: "Wake the camera (WAKEUP_QUERY)",
};

// Plain-language description of what each command does.
const COMMAND_DESCRIPTION: Record<DeviceConfigCommandKey, string> = {
  corekitsw: "Unlocks the custom video server configuration -- required before SERVER/APN/UPLOAD/FILELIST/RSERVICE.",
  server: "Sets where the device connects to report GPS/alarms/telemetry (host and port of the GT06 server).",
  apn: "Sets the mobile data access point (APN) the device must use to connect to the internet.",
  upload_url: "Sets the URL the device uploads recorded video clips to.",
  filelist_url: "Sets the URL the device reports its list of recorded video files to.",
  uploadsw: "Turns on or off the automatic clip upload for an alarm type (SOS, crash, harsh acceleration/braking/turning).",
  timezone: "Sets the device time zone -- critical so the timestamps of recorded clips match real time.",
  timer: "How many seconds between position reports while the engine is on.",
  anglerep: "Reports the position if the device turns by more than this angle, in addition to the normal interval.",
  sosalm: "Enables the device's own SOS alarm function (independent of the physical panic button).",
  mileage: "Enables the device's internal odometer, optionally starting from an initial value in metres.",
  timesync: "Syncs the device's internal clock with GPS satellite time instead of the cellular network.",
  timer_acc_off: "How many seconds between position reports while the engine is OFF.",
  accrep: "Turns on or off reporting each engine on/off change as its own event.",
  crashalm: "Sensitivity level (1 low to 3 high) for an impact to trigger the crash alert.",
  rapidacc_sensitivity: "Sensitivity level (1 low to 3 high) for detecting harsh acceleration.",
  rapiddec_sensitivity: "Sensitivity level (1 low to 3 high) for detecting harsh braking.",
  rapidturn_sensitivity: "Sensitivity level (1 low to 3 high) for detecting harsh turning.",
  rapidtest: "Combined numeric thresholds for the aggressive driving alert (exact meaning of each value not confirmed against real hardware).",
  reboot: "Restarts the device so pending configuration takes effect -- causes a real temporary disconnection.",
  uart: "Configures a wired sensor (door or seat belt): when it triggers, under which speed/ignition condition, and what action it takes.",
  rservice: "Sets where the device pushes its live video stream (RTMP) -- different from SERVER, which is only for GPS/telemetry.",
  senalm: "Enables a vibration/alarm while the engine is on, with a sensitivity level.",
  recordaudio: "Turns audio recording from the main microphone on or off.",
  recordaudio_sub: "Turns audio recording from the secondary (cabin) microphone on or off.",
  volume: "Device speaker volume level, from 0 (muted) to maximum.",
  exdevicesw: "Turns an external RFID reader connected to the device on or off.",
  sensor: "Advanced (raw value) crash alert sensitivity setting -- no documented breakdown beyond the value.",
  shock: "Advanced (raw value) vibration alert sensitivity setting -- no documented breakdown beyond the value.",
  mile: "Changes the unit in which the device reports speed, from km/h to mph or back.",
  defense_time: "Minutes of delay before defence (anti-theft) mode activates after the engine is switched off.",
  shutdowntime: "Minutes of delay before the device shuts down after the engine is switched off.",
  exbatalm: "Alarm when the VEHICLE battery (not the device's) drops below a voltage -- raw parameters, not confirmed against real hardware.",
  fatigue: "Fatigue driving alert after continuous driving time -- raw parameters, not confirmed against real hardware.",
  filter: "Time window between crash events to avoid duplicates from the same jolt.",
  collide: "Impact tolerance -- 7 raw numeric values with no documented breakdown, taken literally from a real reference example.",
  video_capture: "Immediately triggers a one-off recording from the inward or outward camera for the given duration -- an immediate action, not a persistent setting.",
  picture_capture: "Immediately takes a photo from one or both cameras -- an immediate action, not a persistent setting.",
  speed: "Over-speed alert calculated by the device itself (independent of the per-vehicle speed limit this platform already manages).",
  update_firmware: "Downloads and installs a firmware version from the official Jimi IoT server -- can brick the device if interrupted or if an intermediate version is skipped.",
  wakeup_query: "Wakes the camera after it went to sleep when the vehicle was switched off. The device does not reply to this command: if it works, it reports again in about 30 seconds (check \"last seen\"). Jimi documents it for JC450/JC181; it is still unconfirmed on the JC261. It only works if the camera is still connected; if it has fully disconnected, no command reaches it.",
};

// Same four commands as HIGH_RISK_COMMAND_KEYS in app/gt06_config_commands.py --
// they change WHERE the device connects/publishes, or can leave it with broken
// firmware. Same friction as "Cut engine" (DeviceEngineControls): type the
// device label before the button is enabled.
const HIGH_RISK_KEYS: ReadonlySet<DeviceConfigCommandKey> = new Set(["server", "apn", "rservice", "update_firmware"]);

// Groups the picker by source confidence -- 40 ungrouped commands would be
// unreadable. Same rule documented in gt06_config_commands.py: confirmed against
// real hardware > confirmed by a second independent source > single source, not
// yet confirmed.
const COMMAND_GROUPS: { label: string; keys: DeviceConfigCommandKey[] }[] = [
  {
    label: "Confirmed against this project's real hardware",
    keys: ["corekitsw", "server", "apn", "upload_url", "filelist_url", "uploadsw", "timezone", "timer", "anglerep", "sosalm"],
  },
  {
    label: "Confirmed by a second independent source",
    keys: [
      "mileage", "timesync", "timer_acc_off", "accrep", "crashalm",
      "rapidacc_sensitivity", "rapiddec_sensitivity", "rapidturn_sensitivity",
      "rapidtest", "reboot", "uart", "rservice",
    ],
  },
  {
    label: "Not yet confirmed against real hardware",
    keys: [
      "senalm", "recordaudio", "recordaudio_sub", "volume", "exdevicesw",
      "sensor", "shock", "mile", "defense_time", "shutdowntime", "exbatalm",
      "fatigue", "filter", "collide", "video_capture", "picture_capture",
      "speed", "update_firmware",
    ],
  },
  {
    label: "Power and sleep (unconfirmed on the JC261)",
    keys: ["wakeup_query"],
  },
];

const COMMAND_FIELDS: Record<DeviceConfigCommandKey, FieldDef[]> = {
  corekitsw: [],
  server: [
    { key: "host", label: "Server host or IP", type: "text", placeholder: "203.0.113.10" },
    { key: "port", label: "Puerto", type: "number", defaultValue: "5023" },
    { key: "mode", label: "Modo", type: "select", options: opts("1", "0"), defaultValue: "1" },
  ],
  apn: [
    { key: "name", label: "APN name", type: "text", placeholder: "internet" },
    { key: "apn", label: "APN", type: "text", placeholder: "internet" },
    { key: "user", label: "Username (optional)", type: "text" },
    { key: "password", label: "Password (optional)", type: "text" },
  ],
  upload_url: [
    { key: "host", label: "Server host or IP (this platform's)", type: "text", placeholder: "203.0.113.10" },
    { key: "port", label: "Puerto", type: "number", defaultValue: "8083" },
  ],
  filelist_url: [
    { key: "host", label: "Server host or IP (this platform's)", type: "text", placeholder: "203.0.113.10" },
    { key: "port", label: "Puerto", type: "number", defaultValue: "8083" },
  ],
  uploadsw: [
    { key: "alarm_type", label: "Alarm type", type: "select", options: opts("SOS", "CRASH", "RAPIDACC", "RAPIDDEC", "RAPIDTURN") },
    { key: "enabled", label: "Automatic upload enabled", type: "checkbox" },
  ],
  timezone: [{ key: "offset", label: "Offset (+HH:MM or -HH:MM)", type: "text", placeholder: "-07:00" }],
  timer: [{ key: "seconds", label: "Interval in seconds", type: "number", defaultValue: "60" }],
  anglerep: [{ key: "degrees", label: "Angle threshold in degrees", type: "number", defaultValue: "10" }],
  sosalm: [],
  mileage: [{ key: "initial_meters", label: "Initial value in metres (optional)", type: "number" }],
  timesync: [],
  timer_acc_off: [{ key: "seconds", label: "Interval in seconds", type: "number", defaultValue: "3600" }],
  accrep: [{ key: "enabled", label: "Enabled", type: "checkbox" }],
  crashalm: [{ key: "sensitivity", label: "Sensitivity (1 low, 3 high)", type: "select", options: opts("1", "2", "3"), defaultValue: "2" }],
  rapidacc_sensitivity: [{ key: "sensitivity", label: "Sensitivity (1 low, 3 high)", type: "select", options: opts("1", "2", "3"), defaultValue: "2" }],
  rapiddec_sensitivity: [{ key: "sensitivity", label: "Sensitivity (1 low, 3 high)", type: "select", options: opts("1", "2", "3"), defaultValue: "2" }],
  rapidturn_sensitivity: [{ key: "sensitivity", label: "Sensitivity (1 low, 3 high)", type: "select", options: opts("1", "2", "3"), defaultValue: "2" }],
  rapidtest: [
    { key: "accel_threshold", label: "Acceleration threshold", type: "number", defaultValue: "30" },
    { key: "decel_threshold", label: "Braking threshold", type: "number", defaultValue: "40" },
    { key: "turn_threshold", label: "Turning threshold", type: "number", defaultValue: "70" },
  ],
  reboot: [],
  uart: [
    { key: "trigger_mode", label: "Trigger mode", type: "select", options: [
      { value: "disabled", label: "Disabled" },
      { value: "trigger_on_close", label: "On close" },
      { value: "trigger_on_open", label: "On open" },
    ], defaultValue: "trigger_on_close" },
    { key: "acc_state", label: "Ignition condition", type: "select", options: [
      { value: "any", label: "Cualquiera" },
      { value: "acc_on", label: "Only with engine on" },
      { value: "acc_off", label: "Only with engine off" },
    ], defaultValue: "any" },
    { key: "interval_seconds", label: "Interval between detections (seconds)", type: "number", defaultValue: "60" },
    { key: "max_speed_kmh", label: "Maximum speed to count (0 = no limit)", type: "number", defaultValue: "100" },
    { key: "action", label: "Action on trigger", type: "select", options: [
      { value: "short_video", label: "Video corto" },
      { value: "photo", label: "Foto" },
    ], defaultValue: "short_video" },
    { key: "voice_broadcast", label: "Voice prompt", type: "select", options: [
      { value: "none", label: "None" },
      { value: "seatbelt", label: "Seat belt" },
      { value: "door_sensor", label: "Door sensor" },
    ], defaultValue: "none" },
  ],
  rservice: [
    { key: "host", label: "RTMP server host or domain (this platform's)", type: "text", placeholder: "fleet.example.com" },
    { key: "port", label: "Puerto", type: "number", defaultValue: "1935" },
    { key: "app", label: "App RTMP", type: "text", defaultValue: "live" },
  ],
  senalm: [{ key: "sensitivity", label: "Sensitivity (1 low, 3 high)", type: "select", options: opts("1", "2", "3"), defaultValue: "2" }],
  recordaudio: [{ key: "enabled", label: "Enabled", type: "checkbox" }],
  recordaudio_sub: [{ key: "enabled", label: "Enabled", type: "checkbox" }],
  volume: [{ key: "level", label: "Level (0 to 15)", type: "number", defaultValue: "0" }],
  exdevicesw: [{ key: "enabled", label: "Enabled", type: "checkbox" }],
  sensor: [{ key: "value", label: "Value (0 to 255)", type: "number", defaultValue: "255" }],
  shock: [{ key: "value", label: "Value", type: "number", defaultValue: "20" }],
  mile: [{ key: "use_mph", label: "Use miles per hour (MPH)", type: "checkbox" }],
  defense_time: [{ key: "minutes", label: "Minutes of delay", type: "number", defaultValue: "2" }],
  shutdowntime: [{ key: "minutes", label: "Minutes of delay", type: "number", defaultValue: "30" }],
  wakeup_query: [],
  exbatalm: [
    { key: "mode", label: "Modo", type: "number", defaultValue: "0" },
    { key: "voltage", label: "Threshold voltage", type: "number", defaultValue: "115" },
  ],
  fatigue: [
    { key: "param_a", label: "Parameter A", type: "number", defaultValue: "4" },
    { key: "param_b", label: "Parameter B", type: "number", defaultValue: "5" },
  ],
  filter: [{ key: "seconds", label: "Seconds", type: "number", defaultValue: "5" }],
  collide: [
    { key: "p1", label: "Parameter 1", type: "number", defaultValue: "0" },
    { key: "p2", label: "Parameter 2", type: "number", defaultValue: "225" },
    { key: "p3", label: "Parameter 3", type: "number", defaultValue: "0" },
    { key: "p4", label: "Parameter 4", type: "number", defaultValue: "15" },
    { key: "p5", label: "Parameter 5", type: "number", defaultValue: "6" },
    { key: "p6", label: "Parameter 6", type: "number", defaultValue: "70" },
    { key: "p7", label: "Parameter 7", type: "number", defaultValue: "200" },
  ],
  video_capture: [
    { key: "direction", label: "Camera", type: "select", options: [
      { value: "in", label: "Inside (cabin)" },
      { value: "out", label: "Outside (front)" },
    ] },
    { key: "duration_seconds", label: "Duration in seconds", type: "number", defaultValue: "3" },
  ],
  picture_capture: [
    { key: "mode", label: "Camera", type: "select", options: [
      { value: "in", label: "Inside (cabin)" },
      { value: "out", label: "Outside (front)" },
      { value: "inout", label: "Ambas" },
    ] },
  ],
  speed: [
    { key: "p1", label: "Parameter 1", type: "number", defaultValue: "10" },
    { key: "p2", label: "Parameter 2", type: "number", defaultValue: "90" },
    { key: "p3", label: "Parameter 3", type: "number", defaultValue: "1" },
  ],
  update_firmware: [
    { key: "url", label: "Firmware URL (jimi-ota...aliyuncs.com)", type: "text", placeholder: "https://jimi-ota.oss-cn-hongkong.aliyuncs.com/JC261_OTA/.../update.zip" },
  ],
};

const STATUS_KEY: Record<DeviceConfigCommandStatus, string> = {
  pending: "device_config.status_pending",
  success: "device_config.status_success",
  failed: "device_config.status_failed",
  timeout: "device_config.status_timeout",
  device_offline: "device_config.status_offline",
};

const STATUS_TONE: Record<DeviceConfigCommandStatus, BadgeTone> = {
  pending: "brand",
  success: "success",
  failed: "danger",
  timeout: "warning",
  device_offline: "muted",
};

function defaultParamsFor(key: DeviceConfigCommandKey): Record<string, string> {
  const out: Record<string, string> = {};
  for (const f of COMMAND_FIELDS[key]) {
    out[f.key] = f.defaultValue ?? (f.type === "checkbox" ? "false" : f.type === "select" ? f.options![0].value : "");
  }
  return out;
}

function buildParamsPayload(key: DeviceConfigCommandKey, raw: Record<string, string>): Record<string, unknown> {
  const out: Record<string, unknown> = {};
  for (const f of COMMAND_FIELDS[key]) {
    const v = raw[f.key];
    if (f.type === "number") out[f.key] = v === "" ? undefined : Number(v);
    else if (f.type === "checkbox") out[f.key] = v === "true";
    else if (v !== "") out[f.key] = v;
  }
  return out;
}

const PAGE_LIMIT = 20;

export default function DeviceConfigCommands() {
  const { t } = useTranslation();
  const { deviceId } = useParams<{ deviceId: string }>();
  const [searchParams] = useSearchParams();
  const deviceLabel = searchParams.get("device_label") ?? "this unit";
  const { role } = useAuth();
  // Mirrors client side the SAME rule the backend enforces (require_super_admin)
  // -- support can still see the history below, but never sees a "Send" button
  // the backend would reject with 403.
  const canSendCommands = role === "super_admin";

  const [commandKey, setCommandKey] = useState<DeviceConfigCommandKey>("corekitsw");
  const [params, setParams] = useState<Record<string, string>>(defaultParamsFor("corekitsw"));
  const [confirmText, setConfirmText] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [lastResult, setLastResult] = useState<DeviceConfigCommand | null>(null);

  const [offset, setOffset] = useState(0);
  const [page, setPage] = useState<{ items: DeviceConfigCommand[]; total: number } | null>(null);

  function selectCommand(key: DeviceConfigCommandKey) {
    setCommandKey(key);
    setParams(defaultParamsFor(key));
    setConfirmText("");
    setError(null);
  }

  async function reloadHistory() {
    if (!deviceId) return;
    try {
      setPage(await api.listDeviceConfigCommands(deviceId, { limit: PAGE_LIMIT, offset }));
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "error loading the history");
    }
  }

  useEffect(() => {
    reloadHistory();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [deviceId, offset]);

  async function send() {
    if (!deviceId) return;
    setBusy(true);
    setError(null);
    try {
      const result = await api.sendDeviceConfigCommand(deviceId, commandKey, buildParamsPayload(commandKey, params));
      setLastResult(result);
      setOffset(0);
      await reloadHistory();
      setConfirmText("");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "error sending the command");
    } finally {
      setBusy(false);
    }
  }

  if (!deviceId) return null;

  const fields = COMMAND_FIELDS[commandKey];
  const highRisk = HIGH_RISK_KEYS.has(commandKey);
  const canSend = canSendCommands && !busy && (!highRisk || confirmText === deviceLabel);

  return (
    <PageContainer>
      <PageHeader
        title={t("device_config.title")}
        description={`Unit: ${deviceLabel} · GT06 configuration commands (platform only)`}
      />

      <Card className="space-y-3">
        <CardTitle>{t("device_config.send_section")}</CardTitle>
        {error && <Alert>{error}</Alert>}
        {!canSendCommands && (
          <Alert>{t("device_config.support_note")}</Alert>
        )}

        <Field label={t("device_config.field_command")}>
          <Select value={commandKey} onChange={(e) => selectCommand(e.target.value as DeviceConfigCommandKey)} disabled={!canSendCommands}>
            {COMMAND_GROUPS.map((group) => (
              <optgroup key={group.label} label={group.label}>
                {group.keys.map((key) => (
                  <option key={key} value={key}>
                    {COMMAND_LABEL[key]}
                  </option>
                ))}
              </optgroup>
            ))}
          </Select>
        </Field>
        <p className="text-xs text-ink-dim">{COMMAND_DESCRIPTION[commandKey]}</p>

        {fields.map((f) => (
          <Field key={f.key} label={f.label}>
            {f.type === "select" ? (
              <Select value={params[f.key]} onChange={(e) => setParams((p) => ({ ...p, [f.key]: e.target.value }))} disabled={!canSendCommands}>
                {f.options!.map((opt) => (
                  <option key={opt.value} value={opt.value}>
                    {opt.label}
                  </option>
                ))}
              </Select>
            ) : f.type === "checkbox" ? (
              <input
                type="checkbox"
                checked={params[f.key] === "true"}
                onChange={(e) => setParams((p) => ({ ...p, [f.key]: e.target.checked ? "true" : "false" }))}
                disabled={!canSendCommands}
                className="h-4 w-4"
              />
            ) : (
              <Input
                type={f.type === "number" ? "number" : "text"}
                value={params[f.key]}
                placeholder={f.placeholder}
                onChange={(e) => setParams((p) => ({ ...p, [f.key]: e.target.value }))}
                disabled={!canSendCommands}
              />
            )}
          </Field>
        ))}

        {highRisk && canSendCommands && (
          <div className="space-y-2 rounded-sm border border-red-500/40 bg-red-500/5 p-2">
            <p className="text-sm text-ink">
              This command can leave the device unable to connect to this platform (or without live video, or with broken firmware) if anything is wrong. Type{" "}
              <span className="font-data font-semibold text-ink">{deviceLabel}</span> to confirm.
            </p>
            <Input value={confirmText} onChange={(e) => setConfirmText(e.target.value)} placeholder={deviceLabel} />
          </div>
        )}

        <Button disabled={!canSend} onClick={send}>
          {busy ? t("device_config.btn_sending") : t("device_config.btn_send")}
        </Button>

        {lastResult && (
          <div className="space-y-1 rounded-sm border border-line-strong bg-surface-2 p-2 text-xs">
            <div className="flex items-center justify-between">
              <span className="font-data text-ink">{lastResult.raw_text}</span>
              <Badge tone={STATUS_TONE[lastResult.status]}>{t(STATUS_KEY[lastResult.status])}</Badge>
            </div>
            <p className="text-ink-dim">
              {t("device_config.device_reply")} {lastResult.device_reply ? <span className="font-data text-ink">{lastResult.device_reply}</span> : t("device_config.no_reply")}
            </p>
          </div>
        )}
      </Card>

      <Card>
        <CardTitle>{t("device_config.history_section")}</CardTitle>
        {page == null ? (
          <p className="text-sm text-ink-faint">{t("common.loading")}</p>
        ) : page.items.length === 0 ? (
          <EmptyState>{t("device_config.no_history")}</EmptyState>
        ) : (
          <>
            <ul className="divide-y divide-line">
              {page.items.map((c) => (
                <li key={c.id} className="space-y-1 py-3">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-sm font-medium text-ink">{COMMAND_LABEL[c.command_key]}</span>
                    <Badge tone={STATUS_TONE[c.status]}>{t(STATUS_KEY[c.status])}</Badge>
                  </div>
                  <p className="font-data text-xs text-ink-dim">{c.raw_text}</p>
                  <p className="text-xs text-ink-dim">
                    {t("device_config.requested_by")} {c.requested_by_email} · {new Date(c.requested_at).toLocaleString()}
                  </p>
                  <p className="text-xs text-ink-dim">
                    {t("device_config.device_reply")} {c.device_reply ? <span className="font-data text-ink">{c.device_reply}</span> : t("device_config.no_reply")}
                  </p>
                </li>
              ))}
            </ul>
            <div className="mt-3">
              <Pagination total={page.total} limit={PAGE_LIMIT} offset={offset} onOffsetChange={setOffset} />
            </div>
          </>
        )}
      </Card>

      <Link to="/admin" className="text-sm font-medium text-brand-700 hover:underline">
        {t("device_config.back_to_admin")}
      </Link>
    </PageContainer>
  );
}
