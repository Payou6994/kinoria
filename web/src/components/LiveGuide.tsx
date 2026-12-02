import { memo, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { api, type Programme, type ScheduleRow } from "../api";
import { Icon } from "../icons";
import { ALL_CHANNELS, FAVORITES } from "../paths";
import { ChannelLogo, clock } from "./Live";
import { locale, t } from "../i18n";

// Guide des programmes en grille : une ligne par chaîne de la liste choisie (catégorie ou favoris), HOURS heures
// visibles. À la télécommande : ←/→ d'une émission à l'autre, ↑/↓ d'une chaîne à l'autre ; l'émission sélectionnée
// s'affiche en haut avec son résumé, OK lance la chaîne.

const HOURS = 3;
const STEP = 30 * 60; // pas des repères et du décalage « plus tôt / plus tard »

const dayFormat = () => new Intl.DateTimeFormat(locale(), { weekday: "long", day: "numeric", month: "long" });

function slotStart(t = Date.now() / 1000) {
  return Math.floor(t / STEP) * STEP;
}

export function LiveGuide({ list, pid, onPlay }: { list: string; pid: number; onPlay: (id: number) => void }) {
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

  // Lignes mémorisées : sélectionner une émission (focus) ne redessine que le bandeau, pas les ~1 000 chaînes.
  const playRef = useRef(onPlay);
  playRef.current = onPlay;
  const play = useCallback((id: number) => playRef.current(id), []);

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

type Focused = { channel: string; p: Programme };

/** Ligne d'une chaîne : redessinée seulement si ses émissions, la période ou l'heure changent. */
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
  onPlay: (id: number) => void;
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
          const live = start <= now && stop > now;
          return (
            <button
              key={p.start}
              className={`guide-prog${live ? " live" : ""}${stop <= now ? " past" : ""}`}
              style={{ left: `${pct(start)}%`, width: `${pct(stop) - pct(start)}%` }}
              data-nav-item
              onClick={() => onPlay(row.id)}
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
