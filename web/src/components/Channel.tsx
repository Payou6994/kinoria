import { useState } from "react";
import type { Channel } from "../api";
import { locale } from "../i18n";

// Shared by the live TV page, its guide and its player.

// Time formatter, rebuilt when the interface language changes.
let hm: { loc: string; f: Intl.DateTimeFormat } | undefined;
function hourFormat() {
  const loc = locale();
  if (hm?.loc !== loc) hm = { loc, f: new Intl.DateTimeFormat(loc, { hour: "2-digit", minute: "2-digit" }) };
  return hm.f;
}
/** Time of a programme (Unix seconds or ISO date). */
export const clock = (t: number | string) => hourFormat().format(typeof t === "number" ? t * 1000 : new Date(t));

export function ChannelLogo({ channel }: { channel: Channel }) {
  const [failed, setFailed] = useState(false);
  if (channel.logo && !failed) {
    return <img className="channel-logo" src={`/api/live/${channel.id}/logo`} alt="" loading="lazy" onError={() => setFailed(true)} />;
  }
  // No logo: channel initials.
  const initials = channel.name
    .split(/\s+/)
    .filter((w) => /^[\p{L}\p{N}]/u.test(w) && !/^(HD|FHD|UHD|SD|4K|HEVC|H265)$/i.test(w))
    .slice(0, 3)
    .map((w) => (/^\d+$/.test(w) ? w : w[0]))
    .join("")
    .slice(0, 4)
    .toUpperCase();
  return <span className="channel-initials">{initials || "TV"}</span>;
}
