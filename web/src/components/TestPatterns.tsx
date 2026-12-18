import { useEffect, useState } from "react";
import { api, type PatternInfo } from "../api";
import { iosApp, nativePlayer } from "../device";
import { t } from "../i18n";
import { Icon } from "../icons";
import { navigate } from "../router";

const GROUPS: PatternInfo["group"][] = ["sound", "picture", "motion"];

function groupTitle(g: PatternInfo["group"]): string {
  return g === "sound" ? t("Son") : g === "picture" ? t("Image") : t("Fluidité");
}

/** "Test your setup" section of the account page: test patterns bundled with the server (sound, picture, motion). */
export function TestPatterns() {
  const [patterns, setPatterns] = useState<PatternInfo[]>();
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    const ctl = new AbortController();
    api
      .patterns(ctl.signal)
      .then(setPatterns)
      .catch(() => !ctl.signal.aborted && setFailed(true));
    return () => ctl.abort();
  }, []);

  // The phone screen does not change frame rate: no motion patterns there.
  const shown = (patterns ?? []).filter((p) => !(iosApp && p.notOnPhone));

  return (
    <section className="tp panel">
      <h2>{t("Tester mon installation")}</h2>
      {!nativePlayer() && (
        <div className="state" role="note">
          <Icon name="warning" size={18} />
          <span>{t("Sur navigateur, l'image et le son peuvent être convertis : ce test est fiable sur la TV et l'iPhone.")}</span>
        </div>
      )}
      {failed && <p className="muted">{t("Les mires ne sont pas disponibles pour le moment.")}</p>}
      {patterns && !failed && !shown.length && <p className="muted">{t("Aucune mire disponible.")}</p>}
      {!failed && !patterns && <p className="muted">{t("Chargement…")}</p>}
      {GROUPS.map((g) => {
        const list = shown.filter((p) => p.group === g);
        if (!list.length) return null;
        return (
          <div className="tp-g" key={g}>
            <h3>{groupTitle(g)}</h3>
            <div className="tp-list">
              {list.map((p) => (
                <button key={p.id} type="button" className="tp-b" data-nav-item onClick={() => navigate(`/mire/${p.id}`)}>
                  {/* Titles, details and looks come from the server in French: the dictionary translates them. */}
                  <b>{t(p.title)}</b>
                  <small>
                    <span className="q">{p.chip}</span> {t(p.detail)}
                  </small>
                  <em>{t(p.look)}</em>
                </button>
              ))}
            </div>
          </div>
        );
      })}
    </section>
  );
}
