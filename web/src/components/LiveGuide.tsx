import { memo, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { api, type Programme, type ScheduleRow } from "../api";
import { Icon } from "../icons";
import { ALL_CHANNELS, FAVORITES } from "../paths";
import { ChannelLogo, clock } from "./Channel";
import { locale, t } from "../i18n";

// Programme guide as a grid: one line per channel of the chosen list (category or favourites), HOURS hours
// visible. With the remote: ←/→ from one programme to the next, ↑/↓ from one channel to the next; the selected
// programme is shown at the top with its synopsis, OK starts the channel.

const HOURS = 3;
const STEP = 30 * 60; // step of the time marks and of the "earlier / later" shift

const dayFormat = () => new Intl.DateTimeFormat(locale(), { weekday: "long", day: "numeric", month: "long" });

function slotStart(t = Date.now() / 1000) {
  return Math.floor(t / STEP) * STEP;
}

export function LiveGuide({ list, pid, onPlay }: { list: string; pid: number; onPlay: (id: number, replay?: number) => void }) {
  const [from, setFrom] = useState(slotStart);
  const [rows, setRows] = useState<ScheduleRow[] | null>(null);
  const [focus, setFocus] = useState<Focused | null>(null);
  const [now, setNow] = useState(() => Date.now() / 1000);
  const to = from + HOURS * 3600;

  useEffect(() => {
    const t = window.setInterval(() => setNow(Date.now() / 1000), 60_000);
    return () => window.clearInterval(t);
  }, []);

  useEffect(() => {
    const ac = new AbortController();
    setRows(null);
    api
      .schedule(list === ALL_CHANNELS ? { all: true } : list === FAVORITES ? { fav: pid } : { cat: list }, from, HOURS, ac.signal)
      .then((r) => setRows(r.channels))
      .catch(() => !ac.signal.aborted && setRows([]));
    return () => ac.abort();
  }, [list, pid, from]);

  // Memoized lines: selecting a programme (focus) only redraws the banner, not the ~1,000 channels.
  const playRef = useRef(onPlay);
  playRef.current = onPlay;
  const play = useCallback((id: number, replay?: number) => playRef.current(id, replay), []);

  const ticks = useMemo(() => Array.from({ length: (HOURS * 3600) / STEP }, (_, i) => from + i * STEP), [from]);
  const pct = (t: number) => ((Math.min(Math.max(t, from), to) - from) / (to - from)) * 100;

  return (
    <div className="guide">
      <div className="guide-bar" data-nav-row>
        <button className="btn btn-more" data-nav-item onClick={() => setFrom((f) => f - HOURS * 3600 + STEP)} disabled={from <= slotStart() - 3 * 3600}>
          <Icon name="left" size={18} /> {t("Plus tôt")}
        </button>
        <button className="btn btn-more" data-nav-item onClick={() => setFrom(slotStart())}>
          {t("Maintenant")}
        </button>
        <button className="btn btn-more" data-nav-item onClick={() => setFrom((f) => f + HOURS * 3600 - STEP)}>
          {t("Plus tard")} <Icon name="right" size={18} />
        </button>
        <span className="muted guide-day">{dayFormat().format(from * 1000)}</span>
      </div>

      <div className="guide-sticky" data-nav-sticky>
      <div className="guide-detail" aria-live="polite">
        {focus ? (
          <>
            <span className="live-now-time">
              {focus.channel} · {clock(focus.p.start)} – {clock(focus.p.stop)}
            </span>
            <strong className="guide-detail-title">{focus.p.title}</strong>
            {focus.p.description && <span className="guide-detail-desc">{focus.p.description}</span>}
          </>
        ) : (
          <span className="muted">{t("Sélectionnez une émission pour voir son résumé ; OK lance la chaîne.")}</span>
        )}
      </div>

        <div className="guide-head">
          <span className="guide-channel" />
          <span className="guide-track">
            {ticks.map((t) => (
              <span key={t} className="guide-tick" style={{ left: `${pct(t)}%` }}>
                {clock(t)}
              </span>
            ))}
          </span>
        </div>
      </div>

      <div className="guide-grid">
        {rows === null && <p className="muted">{t("Chargement du guide…")}</p>}
        {rows?.length === 0 && <p className="muted">{t("Aucune chaîne dans cette liste.")}</p>}
        {rows?.map((row) => (
          <GuideRow key={row.id} row={row} from={from} to={to} now={now} onPlay={play} onFocusProgramme={setFocus} />
        ))}
      </div>
    </div>
  );
}

/** How far back the archive goes (the server's replayWindow). */
const REPLAY_WINDOW = 7 * 24 * 3600;

type Focused = { channel: string; p: Programme };

/** One channel's line: redrawn only if its programmes, the period or the time change. */
const GuideRow = memo(function GuideRow({
  row,
  from,
  to,
  now,
  onPlay,
  onFocusProgramme,
}: {
  row: ScheduleRow;
  from: number;
  to: number;
  now: number;
  onPlay: (id: number, replay?: number) => void;
  onFocusProgramme: (f: Focused) => void;
}) {
  const pct = (t: number) => ((Math.min(Math.max(t, from), to) - from) / (to - from)) * 100;
  return (
    <div className="guide-row" data-nav-row>
      <button className="guide-channel" data-nav-item onClick={() => onPlay(row.id)} title={t("Regarder {name}", { name: row.name })}>
        <span className="guide-logo">
          <ChannelLogo channel={row} />
        </span>
        <span className="guide-name">
          {row.num ? <span className="channel-num">{row.num}</span> : null}
          {row.name}
        </span>
      </button>
      <span className="guide-track">
        {now >= from && now < to && <span className="guide-now" style={{ left: `${pct(now)}%` }} />} {/* i18n-ignore */}
        {row.programmes.length === 0 && <span className="guide-empty muted">{t("Pas de programme")}</span>}
        {row.programmes.map((p) => {
          const start = Date.parse(p.start) / 1000;
          const stop = Date.parse(p.stop) / 1000;
          // A past programme of a channel whose provider keeps the archive: replayed from its start (ticket #228).
          const replay = !!row.archive && stop <= now && start + REPLAY_WINDOW > now; // i18n-ignore: comparison, not text
          const live = start <= now && stop > now;
          return (
            <button
              key={p.start}
              className={`guide-prog${live ? " live" : ""}${stop <= now ? " past" : ""}${replay ? " replay" : ""}`}
              style={{ left: `${pct(start)}%`, width: `${pct(stop) - pct(start)}%` }}
              data-nav-item
              onClick={() => onPlay(row.id, replay ? start : undefined)}
              onFocus={() => onFocusProgramme({ channel: row.name, p })}
              onMouseEnter={() => onFocusProgramme({ channel: row.name, p })}
              title={`${clock(p.start)} – ${clock(p.stop)} · ${p.title}`}
            >
              <span className="guide-prog-title">{p.title}</span>
              <span className="guide-prog-time">{clock(p.start)}</span>
            </button>
          );
        })}
      </span>
    </div>
  );
});
