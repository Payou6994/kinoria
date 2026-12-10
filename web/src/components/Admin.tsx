import type { User } from "../api";
import { t } from "../i18n";
import { navigate } from "../router";
import { CreditsPage } from "./admin/Credits";
import { HistoryPage } from "./admin/History";
import { Dashboard } from "./admin/Dashboard";
import { ServerSettingsPage } from "./admin/Server";
import { UsersPage } from "./admin/Users";

const sections = () =>
  [
    ["/admin", t("Tableau de bord")],
    ["/admin/serveur", t("Serveur")],
    ["/admin/comptes", t("Comptes")],
    ["/admin/historique", t("Historique")],
    ["/admin/generiques", t("Génériques")],
  ] as const;

export function AdminPage({ path, me }: { path: string; me: User }) {
  let body;
  switch (path) {
    case "/admin/serveur":
      body = <ServerSettingsPage />;
      break;
    case "/admin/comptes":
      body = <UsersPage me={me} />;
      break;
    case "/admin/historique":
      body = <HistoryPage />;
      break;
    case "/admin/generiques":
      body = <CreditsPage />;
      break;
    default:
      body = <Dashboard />;
  }
  return (
    <div className="admin">
      <aside className="admin-nav">
        <h1>{t("Administration")}</h1>
        <nav>
          {sections().map(([to, label]) => (
            <a key={to} href={to} className={path === to ? "active" : ""} onClick={(e) => (e.preventDefault(), navigate(to))}>
              {label}
            </a>
          ))}
        </nav>
      </aside>
      <section className="admin-body">{body}</section>
    </div>
  );
}
