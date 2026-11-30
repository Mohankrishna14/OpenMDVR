import { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { api, type Alarm, type AlarmSeverity } from "../lib/api";
import { alarmMayHaveMedia, alarmTypeLabel } from "../lib/alarmLabels";
import { AlarmMedia } from "./AlarmMedia";
import { Badge, Button, Card, type BadgeTone } from "./ui";

const TONE: Record<AlarmSeverity, BadgeTone> = { critical: "danger", warning: "warning", info: "brand" };
const RANK: Record<AlarmSeverity, number> = { info: 0, warning: 1, critical: 2 };
const PAGE = 10;
const REFRESH_MS = 15_000;

interface Group {
  type: string;
  alarms: Alarm[]; // newest first
  severity: AlarmSeverity;
  unacknowledged: number;
}

function group(alarms: Alarm[]): Group[] {
  const by = new Map<string, Alarm[]>();
  for (const a of alarms) {
    const l = by.get(a.alarm_type);
    if (l) l.push(a);
    else by.set(a.alarm_type, [a]);
  }
  const out: Group[] = [];
  for (const [type, list] of by) {
    list.sort((x, y) => new Date(y.time).getTime() - new Date(x.time).getTime());
    out.push({
      type,
      alarms: list,
      severity: list.reduce<AlarmSeverity>((s, a) => (RANK[a.severity] > RANK[s] ? a.severity : s), "info"),
      unacknowledged: list.filter((a) => !a.acknowledged_at).length,
    });
  }
  // The type with the most recent alarm first.
  return out.sort((a, b) => new Date(b.alarms[0].time).getTime() - new Date(a.alarms[0].time).getTime());
}

// One block per kind of alert, with how many there are; open a block to see
// each occurrence (with its photos/video when the camera sent any).
export function AlertGroups({ deviceId }: { deviceId?: string | null }) {
  const { t } = useTranslation();
  const [alarms, setAlarms] = useState<Alarm[] | null>(null);
  const [error, setError] = useState(false);
  const [open, setOpen] = useState<string | null>(null);
  const [shown, setShown] = useState<Record<string, number>>({});
  const [busy, setBusy] = useState<string | null>(null);

  const load = useCallback(async () => {
    try {
      setAlarms(await api.listAlarms({ limit: 500, deviceId: deviceId ?? undefined }));
      setError(false);
    } catch {
      setError(true);
    }
  }, [deviceId]);

  useEffect(() => {
    load();
    const id = setInterval(load, REFRESH_MS);
    return () => clearInterval(id);
  }, [load]);

  const groups = useMemo(() => (alarms ? group(alarms) : []), [alarms]);

  async function ack(ids: string[], key: string) {
    setBusy(key);
    try {
      await Promise.all(ids.map((id) => api.acknowledgeAlarm(id)));
      await load();
    } finally {
      setBusy(null);
    }
  }

  if (error && !alarms) return <p className="text-xs text-red-400">{t("alert_groups.failed")}</p>;
  if (!alarms) return null;
  if (groups.length === 0) return null;

  return (
    <section className="space-y-2">
      <h2 className="text-sm font-semibold text-ink">{t("alert_groups.title")}</h2>
      <div className="grid gap-2 sm:grid-cols-2 xl:grid-cols-3">
        {groups.map((g) => {
          const isOpen = open === g.type;
          return (
            <Card key={g.type} className={`p-3 ${isOpen ? "sm:col-span-2 xl:col-span-3" : ""}`}>
              <button type="button" className="flex w-full items-start justify-between gap-3 text-left" onClick={() => setOpen(isOpen ? null : g.type)}>
                <div className="min-w-0">
                  <div className="flex items-center gap-2">
                    <Badge tone={TONE[g.severity]}>{t(`severity_short.${g.severity}`)}</Badge>
                    <span className="truncate text-sm font-semibold text-ink">{alarmTypeLabel(g.type)}</span>
                  </div>
                  <p className="mt-1 text-xs text-ink-dim">
                    {t("alert_groups.latest")}: {new Date(g.alarms[0].time).toLocaleString()}
                  </p>
                </div>
                <div className="shrink-0 text-right">
                  <div className="text-2xl font-semibold leading-none text-ink">{g.alarms.length}</div>
                  {g.unacknowledged > 0 && (
                    <div className="mt-1 text-[11px] text-rose-300">{t("alert_groups.unacknowledged", { count: g.unacknowledged })}</div>
                  )}
                </div>
              </button>

              {isOpen && (
                <div className="mt-3 space-y-2 border-t border-line pt-3">
                  {g.unacknowledged > 0 && (
                    <Button
                      variant="secondary"
                      disabled={busy === g.type}
                      onClick={() => ack(g.alarms.filter((a) => !a.acknowledged_at).map((a) => a.id), g.type)}
                    >
                      {t("alert_groups.acknowledge_all")}
                    </Button>
                  )}
                  <ul className="divide-y divide-line">
                    {g.alarms.slice(0, shown[g.type] ?? PAGE).map((a) => (
                      <li key={a.id} className="space-y-1.5 py-2">
                        <div className="flex items-center justify-between gap-2">
                          <div className="text-xs text-ink">
                            {new Date(a.time).toLocaleString()}
                            <span className="ml-2 text-ink-dim">{a.device_label}</span>
                          </div>
                          {a.acknowledged_at ? (
                            <Badge tone="muted">{t("device_detail.acknowledged")}</Badge>
                          ) : (
                            <Button variant="secondary" disabled={busy === a.id} onClick={() => ack([a.id], a.id)}>
                              {t("device_detail.acknowledge")}
                            </Button>
                          )}
                        </div>
                        {alarmMayHaveMedia(a.alarm_type) && <AlarmMedia alarmId={a.id} alarmTime={a.time} />}
                      </li>
                    ))}
                  </ul>
                  {g.alarms.length > (shown[g.type] ?? PAGE) && (
                    <Button variant="ghost" onClick={() => setShown((s) => ({ ...s, [g.type]: (s[g.type] ?? PAGE) + PAGE }))}>
                      {t("alert_groups.show_more")}
                    </Button>
                  )}
                </div>
              )}
            </Card>
          );
        })}
      </div>
    </section>
  );
}
