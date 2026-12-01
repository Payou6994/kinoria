import { Icon } from "../icons";

/** Action d'un état vide : un bouton, sélectionnable à la télécommande. */
export interface EmptyAction {
  label: string;
  onClick: () => void;
  /** Action principale (aplat vermillon) ; sinon bouton contour ivoire. */
  primary?: boolean;
}

/**
 * État vide ou erreur (maquette « Avant-première », rubrique « États vides et erreurs ») : un mot-clé en capitales,
 * une phrase qui dit ce qui se passe, une explication en texte atténué et au moins une action. Les erreurs gardent le
 * rose et l'icône (error), jamais le vermillon.
 */
export function EmptyState({
  kicker,
  title,
  text,
  actions,
  error,
}: {
  kicker: string;
  title: string;
  text?: string;
  actions: EmptyAction[];
  error?: boolean;
}) {
  return (
    <div className={`empty-state${error ? " is-error" : ""}`} role={error ? "alert" : "status"} data-nav-row>
      <span className="empty-kicker">{kicker}</span>
      <p className="empty-title">
        {error && <Icon name="warning" size={20} />}
        {title}
      </p>
      {text && <p className="empty-text">{text}</p>}
      <div className="empty-actions">
        {actions.map((a, i) => (
          <button key={a.label} className={`btn ${a.primary ? "btn-play" : "btn-more"}`} onClick={a.onClick} autoFocus={i === 0} data-nav-item>
            {a.label}
          </button>
        ))}
      </div>
    </div>
  );
}
