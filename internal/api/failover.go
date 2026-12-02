package api

import (
	"net/http"
	"sort"
	"strconv"

	"kinoria/internal/source"
	"kinoria/internal/store"
)

// Bascule entre sources (ticket #28) : quand la source de la version choisie n'a plus de connexion libre (ou que son
// fournisseur refuse le flux), la lecture passe sur la même œuvre chez une autre source, la mieux classée parmi
// celles pas encore essayées. Le premier qui lance garde la main : on ne coupe jamais une lecture en cours.

// refSource : source (n° 1, 2…) d'un flux à lire, d'après sa clé.
func refSource(ref source.Ref) int64 {
	n, err := strconv.ParseInt(ref.ID, 10, 64)
	if err != nil {
		return 1
	}
	sid, _ := store.DecodeKey(n)
	return sid
}

// withSource : la même requête, avec la version imposée (?source=).
func withSource(r *http.Request, id int64) *http.Request {
	r2 := r.Clone(r.Context())
	q := r2.URL.Query()
	q.Set("source", strconv.FormatInt(id, 10))
	r2.URL.RawQuery = q.Encode()
	return r2
}

// alternative : publication du titre chez une source pas encore essayée (préférence de l'administrateur d'abord,
// puis la mieux classée des versions de cette source). ok faux s'il n'y en a pas.
func (s *Server) alternative(r *http.Request, t *store.Title, src source.Source, tried map[int64]bool) (int64, bool) {
	streams, err := s.st.Streams(r.Context(), t.ID)
	if err != nil {
		return 0, false
	}
	denied := s.viewer(r).denied
	var keys []int64
	for _, st := range streams {
		sid, _ := store.DecodeKey(st.Key)
		if !tried[sid] && !denied[st.Category] && s.app.SourceByID(sid) != nil {
			keys = append(keys, st.Key)
		}
	}
	if len(keys) == 0 {
		return 0, false
	}
	// Versions les mieux classées d'abord (même ordre que le choix par défaut), puis par source préférée.
	rank := map[int64]int{}
	if t.Kind == "movie" {
		if srcs, err := s.loadSources(r.Context(), t, src); err == nil {
			runtime, _ := s.st.Runtime(r.Context(), t.ID)
			for i, v := range sourceViews(s.viewer(r).filterSources(srcs), s.versionRules(), capsOf(r), runtime) {
				rank[v.ID] = i
			}
		}
	}
	sort.SliceStable(keys, func(i, j int) bool {
		si, _ := store.DecodeKey(keys[i])
		sj, _ := store.DecodeKey(keys[j])
		if a, b := s.app.SourceRank(si), s.app.SourceRank(sj); a != b {
			return a < b
		}
		ri, oki := rank[keys[i]]
		rj, okj := rank[keys[j]]
		if oki != okj {
			return oki
		}
		return ri < rj
	})
	return keys[0], true
}

// started indique si la réponse a déjà commencé (une bascule n'est alors plus possible).
func started(w http.ResponseWriter) bool {
	sw, ok := w.(*sentWriter)
	return ok && sw.sent
}
