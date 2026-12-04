import { useEffect, useRef, useState } from "react";
import { admin, type ProviderSource, type ProviderSourceInput, type TestResult } from "../api";
import { errorText, locale, t, tn } from "../i18n";
import { useBackClose } from "../useBackClose";
import { useFocusTrap } from "../useFocusTrap";

/**
 * Sources (several providers, ticket #28; mock-up, "Sources"): the order is the preference; a movie or a
 * channel available from several sources is played from the first one that has a free connection and responds. Source
 * no. 1 is the account set above.
 */
export function SourcesPanel() {
  const [list, setList] = useState<ProviderSource[] | null>(null);
  const [editing, setEditing] = useState<ProviderSource | "new" | null>(null);
  const [confirm, setConfirm] = useState<ProviderSource | null>(null);
  useBackClose(confirm !== null, () => setConfirm(null));
  const confirmBox = useRef<HTMLDivElement>(null);
  useFocusTrap(confirmBox, confirm !== null);
  const [error, setError] = useState<string>();

  const reload = () =>
    admin
      .sources()
      .then(setList)
      .catch((e) => setError(errorText(e)));
  useEffect(() => {
    void reload();
  }, []);

  const act = async (p: Promise<unknown>) => {
    setError(undefined);
    try {
      await p;
    } catch (e) {
      setError(errorText(e));
    }
    await reload();
  };

  if (!list) return null;
  return (
    <div className="panel">
      <h3>{t("Sources")}</h3>
      <p className="muted">
        {t(
          "L'ordre est la préférence : un film ou une chaîne présents chez plusieurs sources se lisent chez la première qui a une connexion libre et répond ; sinon la lecture bascule sur la suivante. Un même film chez deux sources apparaît comme deux versions de la fiche.",
        )}
      </p>
      <div className="srcs">
        {list.map((s, i) => (
          <div key={s.id} className={`src${s.error ? " down" : ""}`}>
            <span className="src-rank">{(i + 1).toLocaleString(locale())}</span>
            <div>
              <b>{s.name}</b>
              <small>
                <span className={`q ${s.kind === "m3u" ? "qhdr" : "q4k"}`}>{s.kind === "m3u" ? t("Liste M3U") : "Xtream"}</span>
                {[
                  s.host,
                  s.account,
                  s.titles ? tn(s.titles, "{n} titre", "{n} titres") : "",
                  s.channels ? tn(s.channels, "{n} chaîne", "{n} chaînes") : "",
                  s.enabled ? "" : t("désactivée"),
                ]
                  .filter(Boolean)
                  .join(" · ")}
              </small>
              {s.error && <small className="error">{s.error}</small>}
            </div>
            <div className="src-acts">
              {!s.primary && (
                <button type="button" className="btn btn-outline" onClick={() => setEditing(s)}>
                  {t("Modifier")}
                </button>
              )}
              {i > 0 && (
                <button type="button" className="btn btn-outline" aria-label={t("Monter")} onClick={() => act(admin.moveSource(s.id, -1))}>
                  ↑
                </button>
              )}
              {i < list.length - 1 && (
                <button type="button" className="btn btn-outline" aria-label={t("Descendre")} onClick={() => act(admin.moveSource(s.id, 1))}>
                  ↓
                </button>
              )}
              {!s.primary && (
                <button type="button" className="btn btn-danger-outline" onClick={() => setConfirm(s)}>
                  {t("Retirer")}
                </button>
              )}
            </div>
          </div>
        ))}
        {editing === null && (
          <div className="btns">
            <button type="button" className="btn btn-more" onClick={() => setEditing("new")}>
              {t("Ajouter une source")}
            </button>
          </div>
        )}
      </div>
      {error && <p className="error" role="alert">{error}</p>}
      {editing !== null && (
        <SourceForm
          initial={editing === "new" ? undefined : editing}
          onDone={async () => {
            setEditing(null);
            await reload();
          }}
        />
      )}
      {confirm && (
        <div ref={confirmBox} className="confirm" role="alertdialog" aria-modal="true" aria-label={t("Retirer la source")}>
          <p>{t("Retirer la source {name} ? Ses films et chaînes disparaissent du catalogue (sauf ceux qu'une autre source propose aussi).", { name: confirm.name })}</p>
          <div className="gate-actions">
            <button
              className="btn btn-danger"
              onClick={() => {
                const c = confirm;
                setConfirm(null);
                void act(admin.deleteSource(c.id));
              }}
            >
              {t("Retirer")}
            </button>
            <button className="btn btn-outline" onClick={() => setConfirm(null)}>
              {t("Annuler")}
            </button>
          </div>
        </div>
      )}
    </div>
  );
}

/** Adding or editing a source (Xtream or M3U list), with a test before saving. */
function SourceForm({ initial, onDone }: { initial?: ProviderSource; onDone: () => void }) {
  const [v, setV] = useState<ProviderSourceInput>({
    kind: initial?.kind ?? "xtream",
    name: initial?.name ?? "",
    url: initial?.url ?? "",
    username: initial?.username ?? "",
    password: "",
    userAgent: initial?.userAgent ?? "",
    maxStreams: initial?.maxStreams ?? 0,
    enabled: initial?.enabled ?? true,
  });
  const [test, setTest] = useState<TestResult>();
  const [error, setError] = useState<string>();
  const set = (p: Partial<ProviderSourceInput>) => setV((cur) => ({ ...cur, ...p }));
  const xtream = v.kind === "xtream";

  const save = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(undefined);
    try {
      if (initial) await admin.updateSource(initial.id, v);
      else await admin.createSource(v);
      onDone();
    } catch (err) {
      setError(errorText(err));
    }
  };

  return (
    <form className="panel-sub" onSubmit={save}>
      <div className="form-grid">
        <label className="field">
          <span>{t("Sorte de source")}</span>
          <select value={v.kind} onChange={(e) => set({ kind: e.target.value as "xtream" | "m3u" })}>
            <option value="xtream">{"Xtream Codes"}</option>
            <option value="m3u">{t("Liste M3U")}</option>
          </select>
        </label>
        <label className="field">
          <span>{t("Nom")}</span>
          <input value={v.name} maxLength={40} onChange={(e) => set({ name: e.target.value })} required />
        </label>
        <label className="field">
          <span>{xtream ? t("Adresse du serveur") : t("Adresse de la liste")}</span>
          <input
            value={v.url}
            onChange={(e) => set({ url: e.target.value })}
            placeholder={xtream ? t("http://fournisseur.example:8080") : t("http://fournisseur.example/liste.m3u")}
            required
          />
        </label>
        {xtream && (
          <>
            <label className="field">
              <span>{t("Identifiant")}</span>
              <input value={v.username} onChange={(e) => set({ username: e.target.value })} autoComplete="off" />
            </label>
            <label className="field">
              <span>{t("Mot de passe")}</span>
              <input
                type="password"
                value={v.password}
                onChange={(e) => set({ password: e.target.value })}
                placeholder={initial?.passwordSet ? t("inchangé") : ""}
                autoComplete="new-password"
              />
            </label>
          </>
        )}
        <label className="field">
          <span>{t("Connexions simultanées")}</span>
          <input type="number" min={0} max={20} value={v.maxStreams} onChange={(e) => set({ maxStreams: Math.max(0, Number(e.target.value) || 0) })} />
          <small className="muted">{xtream ? t("0 : la limite du compte Xtream.") : t("0 : une seule.")}</small>
        </label>
        <label className="field">
          <span>{t("User-Agent (facultatif)")}</span>
          <input value={v.userAgent} onChange={(e) => set({ userAgent: e.target.value })} placeholder={"Kinoria"} />
        </label>
      </div>
      <label className="check">
        <input type="checkbox" checked={v.enabled} onChange={(e) => set({ enabled: e.target.checked })} />
        {t("Source en service")}
      </label>
      {test && <p className={test.ok ? "ok" : "error"}>{test.message}</p>}
      {error && <p className="error" role="alert">{error}</p>}
      <div className="btns">
        <button type="button" className="btn btn-more" onClick={() => admin.testSource(v).then(setTest).catch((e) => setError(errorText(e)))}>
          {t("Essayer")}
        </button>
        <button type="submit" className="btn btn-play">
          {t("Enregistrer")}
        </button>
        <button type="button" className="btn btn-outline" onClick={onDone}>
          {t("Annuler")}
        </button>
      </div>
    </form>
  );
}
