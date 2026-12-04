import { locale } from "../../i18n";

// Formats shared by the administration pages.
export const when = (iso?: string) =>
  iso && !iso.startsWith("0001") ? new Intl.DateTimeFormat(locale(), { dateStyle: "short", timeStyle: "short" }).format(new Date(iso)) : "—";
export const num = (n: number) => n.toLocaleString(locale());
export const dateTime = (ms: number) => new Intl.DateTimeFormat(locale(), { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" }).format(ms);
