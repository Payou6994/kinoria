/** What a home page depends on: the server composes it for the account, the profile (kids limit, language) and the filters. */
export interface HomeFor {
  user: number;
  profile: number;
  lang: string;
  kind?: string;
  genre?: string;
  view?: string;
}

export function homeKey(p: HomeFor): string {
  return [p.user, p.profile, p.lang, p.kind ?? "", p.genre ?? "", p.view ?? ""].join("|");
}
