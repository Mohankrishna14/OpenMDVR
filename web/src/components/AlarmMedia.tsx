import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { api, type AlarmMediaItem } from "../lib/api";

// Photos / audio / video an ADAS/DSM camera uploaded as evidence of an alarm.
// The camera sends them seconds after the alarm (over its own 4G link), so a
// recent alarm with no media yet is polled a few times before giving up.
const POLL_MS = 10_000;
const MAX_POLLS = 9;
const RECENT_MS = 10 * 60_000;

function Picture({ alarmId, item }: { alarmId: string; item: AlarmMediaItem }) {
  const { t } = useTranslation();
  const [url, setUrl] = useState<string | null>(null);
  const [failed, setFailed] = useState(false);
  const [big, setBig] = useState(false);

  useEffect(() => {
    let revoked = false;
    let objectUrl: string | null = null;
    api
      .getAlarmMediaBlob(alarmId, item.id)
      .then((b) => {
        if (revoked) return;
        objectUrl = URL.createObjectURL(b);
        setUrl(objectUrl);
      })
      .catch(() => !revoked && setFailed(true));
    return () => {
      revoked = true;
      if (objectUrl) URL.revokeObjectURL(objectUrl);
    };
  }, [alarmId, item.id]);

  if (failed) return <p className="text-xs text-red-400">{t("alarm_media.failed")}</p>;
  if (!url) return <div className="h-24 w-36 animate-pulse rounded-sm bg-surface-2" />;
  return (
    <>
      <button type="button" onClick={() => setBig(true)} title={t("alarm_media.open")} className="block">
        <img src={url} alt={item.file_name} className="h-24 w-auto rounded-sm border border-line object-cover" />
      </button>
      {big && (
        <div
          role="dialog"
          aria-modal="true"
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/80 p-4"
          onClick={() => setBig(false)}
        >
          <img src={url} alt={item.file_name} className="max-h-full max-w-full rounded-sm" />
          <button
            type="button"
            className="absolute right-4 top-4 rounded-sm bg-black/60 px-3 py-1 text-sm text-white"
            onClick={() => setBig(false)}
          >
            {t("alarm_media.close")}
          </button>
        </div>
      )}
    </>
  );
}

function Video({ alarmId, item }: { alarmId: string; item: AlarmMediaItem }) {
  const { t } = useTranslation();
  const [url, setUrl] = useState<string | null>(null);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    let revoked = false;
    let objectUrl: string | null = null;
    api
      .getAlarmMediaBlob(alarmId, item.id)
      .then((b) => {
        if (revoked) return;
        objectUrl = URL.createObjectURL(b);
        setUrl(objectUrl);
      })
      .catch(() => !revoked && setFailed(true));
    return () => {
      revoked = true;
      if (objectUrl) URL.revokeObjectURL(objectUrl);
    };
  }, [alarmId, item.id]);

  if (failed) return <p className="text-xs text-red-400">{t("alarm_media.failed")}</p>;
  if (!url) return <div className="h-32 w-56 animate-pulse rounded-sm bg-surface-2" />;
  return <video src={url} controls playsInline preload="metadata" className="max-h-64 max-w-full rounded-sm border border-line bg-black" />;
}

function DownloadLink({ alarmId, item, note }: { alarmId: string; item: AlarmMediaItem; note?: string }) {
  const { t } = useTranslation();
  const [busy, setBusy] = useState(false);
  const download = async () => {
    setBusy(true);
    try {
      const blob = await api.getAlarmMediaBlob(alarmId, item.id);
      const a = document.createElement("a");
      a.href = URL.createObjectURL(blob);
      a.download = item.file_name;
      a.click();
      setTimeout(() => URL.revokeObjectURL(a.href), 10_000);
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="text-xs">
      <button type="button" disabled={busy} onClick={download} className="text-brand-300 underline">
        {t("alarm_media.download")}: {item.file_name} ({Math.max(1, Math.round(item.size_bytes / 1024))} KB)
      </button>
      {note && <p className="text-ink-faint">{note}</p>}
    </div>
  );
}

export function AlarmMedia({ alarmId, alarmTime }: { alarmId: string; alarmTime?: string }) {
  const { t } = useTranslation();
  const [items, setItems] = useState<AlarmMediaItem[] | null>(null);
  const [error, setError] = useState(false);
  const polls = useRef(0);

  useEffect(() => {
    let cancelled = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    polls.current = 0;
    const recent = alarmTime ? Date.now() - new Date(alarmTime).getTime() < RECENT_MS : false;

    const load = async () => {
      try {
        const list = await api.listAlarmMedia(alarmId);
        if (cancelled) return;
        setItems(list);
        setError(false);
        if (list.length === 0 && recent && polls.current++ < MAX_POLLS) {
          timer = setTimeout(load, POLL_MS);
        }
      } catch {
        if (!cancelled) setError(true);
      }
    };
    load();
    return () => {
      cancelled = true;
      if (timer) clearTimeout(timer);
    };
  }, [alarmId, alarmTime]);

  if (error) return <p className="text-xs text-red-400">{t("alarm_media.failed")}</p>;
  if (items === null) return <p className="text-xs text-ink-faint">{t("alarm_media.loading")}</p>;
  if (items.length === 0) {
    const waiting = alarmTime ? Date.now() - new Date(alarmTime).getTime() < RECENT_MS : false;
    return <p className="text-xs text-ink-faint">{waiting ? t("alarm_media.waiting") : t("alarm_media.none")}</p>;
  }

  const pictures = items.filter((i) => i.kind === "picture");
  const videos = items.filter((i) => i.kind === "video" && i.content_type === "video/mp4");
  // Raw video the browser cannot play is a download; the camera's small
  // telemetry/text file is not shown at all.
  const others = items.filter((i) => (i.kind === "video" && i.content_type !== "video/mp4") || i.kind === "audio");
  return (
    <div className="space-y-2">
      {pictures.length > 0 && (
        <div className="flex flex-wrap gap-2">
          {pictures.map((i) => (
            <Picture key={i.id} alarmId={alarmId} item={i} />
          ))}
        </div>
      )}
      {videos.map((i) => (
        <Video key={i.id} alarmId={alarmId} item={i} />
      ))}
      {others.map((i) => (
        <DownloadLink
          key={i.id}
          alarmId={alarmId}
          item={i}
          note={i.kind === "video" ? t("alarm_media.video_note") : undefined}
        />
      ))}
    </div>
  );
}
