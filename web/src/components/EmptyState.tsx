import { errorText, t } from "../i18n";
import { Icon } from "../icons";

/** Empty-state action: a button, selectable with the remote. */
export interface EmptyAction {
  label: string;
  onClick: () => void;
  /** Main action (vermilion fill); otherwise ivory outline button. */
  primary?: boolean;
}

/**
 * Empty state or error ("Avant-première" mock-up, "Empty states and errors" section): a keyword in capitals,
 * a sentence saying what is happening, an explanation in muted text and at least one action. Errors keep the
 * pink and the icon (error), never vermilion.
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

/**
 * A page that could not load (server unreachable, slow network…, ticket #159): the error state of the mockup with
 * « Réessayer », instead of a blank page, a raw message or an endless « Chargement… ». back: second action.
 */
export function LoadError({ kicker, error, onRetry, back }: { kicker: string; error: unknown; onRetry: () => void; back?: EmptyAction }) {
  return (
    <EmptyState
      error
      kicker={kicker}
      title={t("Le chargement n'a pas abouti")}
      text={errorText(error)}
      actions={[{ label: t("Réessayer"), onClick: onRetry, primary: true }, ...(back ? [back] : [])]}
    />
  );
}
