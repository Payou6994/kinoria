import { useEffect, useRef, useState } from "react";
import { api } from "../api";
import { installUpdate, nativeApp, nativeHas, type UpdateState } from "../device";
import { t } from "../i18n";
import { useBackClose } from "../useBackClose";

/** Build number whose update the user postponed (« Plus tard »): offered again only for a newer one. */
const LATER = "kinoria-update-later";

function postponed(): number {
  try {
    return Number(localStorage.getItem(LATER)) || 0;
  } catch {
    return 0;
  }
}

/** Version with a non-breaking hyphen: « 1.3.0-12 » is not split over two lines. */
const unbroken = (v: string) => v.replace(/-/g, "‑");

/**
 * « Mise à jour disponible » (ticket #239): the Android app (TV, phone) is older than the APK this server carries; the
 * app downloads it from the server and opens the system installer. Shown once at start, hidden until the next version
 * with « Plus tard ».
 */
export default function AppUpdate() {
  const [offer, setOffer] = useState<{ version: string; code: number; current?: string }>();
  const [state, setState] = useState<UpdateState>({});
  const busy = state.progress !== undefined || state.installing;
  const first = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    if (!nativeHas("update")) return;
    const app = nativeApp();
    const ctl = new AbortController();
    api
      .tvApp(ctl.signal)
      .then((s) => {
        if (s.code > (app.code ?? 0) && s.code > postponed()) setOffer({ version: unbroken(s.version), code: s.code, current: app.version && unbroken(app.version) });
      })
      .catch(() => {}); // no APK on this server: nothing to offer
    return () => ctl.abort();
  }, []);

  useEffect(() => {
    const w = window as unknown as { kinoriaUpdate?: (s: UpdateState) => void };
    w.kinoriaUpdate = (s) => setState(s);
    return () => {
      delete w.kinoriaUpdate;
    };
  }, []);

  useEffect(() => {
    if (offer && !busy) first.current?.focus();
  }, [offer, busy]);

  const later = () => {
    if (!offer) return;
    try {
      localStorage.setItem(LATER, String(offer.code));
    } catch {
      // private storage: offered again at the next start
    }
    setOffer(undefined);
  };
  useBackClose(!!offer, later);

  if (!offer) return null;
  const start = () => {
    setState({ progress: 0 });
    installUpdate(`${location.origin}/kinoria-tv.apk`);
  };

  let body;
  if (state.installing) body = (
      <div className="state wait" role="status">
        <span className="spin" aria-hidden="true" />
        {t("Ouverture de l'installateur…")}
      </div>
    );
  else if (state.progress !== undefined)
    body = (
      <div className="state wait" role="status">
        <span className="spin" aria-hidden="true" />
        {t("Téléchargement depuis votre serveur… {pct} %", { pct: String(state.progress) })}
      </div>
    );
  else
    body = (
      <>
        <p className="update-what">
          {offer.current
            ? t("Kinoria {version} est prête sur votre serveur (vous avez la {current}).", { version: offer.version, current: offer.current })
            : t("Kinoria {version} est prête sur votre serveur.", { version: offer.version })}
        </p>
        {state.error ? (
          <p className="error" role="alert">
            {state.error}
          </p>
        ) : (
          <p className="muted">
            {state.permission
              ? t("Autorisez Kinoria à installer des applications, puis revenez et choisissez « Réessayer ». Fire TV : Paramètres › Appareil et logiciel › Options pour les développeurs › Installer des applications inconnues › Kinoria.")
              : t("La première fois, l'appareil demande d'autoriser Kinoria à installer des applications.")}
          </p>
        )}
        <div className="setup-actions" data-nav-row>
          <button ref={first} className="btn btn-play" onClick={start} data-nav-item>
            {state.error || state.permission ? t("Réessayer") : t("Mettre à jour")}
          </button>
          <button className="btn btn-more" onClick={later} data-nav-item>
            {t("Plus tard")}
          </button>
        </div>
      </>
    );

  return (
    <div className="app-update" role="dialog" aria-modal="true" aria-label={t("Mise à jour disponible")}>
      <div className="setup-card">
        <span className="brand" /* i18n-ignore: product name */>kinoria</span>
        <span className="lab">{t("Mise à jour disponible")}</span>
        {body}
      </div>
    </div>
  );
}
