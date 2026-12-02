package api

import (
	"net/http"
	"strings"
	"sync"
	"time"

	"kinoria/internal/store"
)

// Droits par compte (phase 4.2) : un compte restreint ne voit et ne lit que les types (films, séries, TV) et les
// catégories du fournisseur autorisés. Le filtrage est fait ici, côté serveur, pour toutes les listes et la lecture ;
// l'interface masque en plus ce qui ne sert à rien (menus).

// hiddenTTL : durée de vie du calcul des titres masqués pour une liste de catégories interdites.
const hiddenTTL = 5 * time.Minute

type hiddenCache struct {
	mu sync.Mutex
	m  map[string]hiddenEntry
}

type hiddenEntry struct {
	ids map[int64]bool
	at  time.Time
}

// viewer décrit ce que le compte de la requête a le droit de voir.
type viewer struct {
	rights store.Rights
	maxAge int            // profil enfant : âge maximal des contenus (0 : adulte)
	hidden map[int64]bool // titres dont toutes les versions sont dans des catégories interdites
	denied map[string]bool
}

func (s *Server) viewer(r *http.Request) viewer {
	rights := currentUser(r).Effective()
	v := viewer{rights: rights, maxAge: s.kidsAge(r), denied: map[string]bool{}}
	for _, c := range rights.DeniedCategories {
		v.denied[c] = true
	}
	if len(rights.DeniedCategories) == 0 {
		return v
	}
	key := strings.Join(rights.DeniedCategories, "\n")
	s.hidden.mu.Lock()
	e, ok := s.hidden.m[key]
	s.hidden.mu.Unlock()
	if !ok || time.Since(e.at) > hiddenTTL {
		ids, err := s.st.HiddenTitles(r.Context(), rights.DeniedCategories)
		if err != nil {
			ids = map[int64]bool{}
		}
		e = hiddenEntry{ids: ids, at: time.Now()}
		s.hidden.mu.Lock()
		if s.hidden.m == nil {
			s.hidden.m = map[string]hiddenEntry{}
		}
		s.hidden.m[key] = e
		s.hidden.mu.Unlock()
	}
	v.hidden = e.ids
	return v
}

// allows indique si le compte peut voir et lire ce titre.
func (v viewer) allows(t *store.Title) bool {
	switch {
	case t == nil:
		return false
	case t.Kind == "movie" && v.rights.NoMovies, t.Kind == "series" && v.rights.NoSeries:
		return false
	case !store.KidsAllowed(t, v.maxAge):
		return false
	}
	return !v.hidden[t.ID]
}

// filter garde les titres autorisés (sans copie quand le compte n'a pas de restriction).
func (v viewer) filter(items []store.Title) []store.Title {
	if !v.restricted() {
		return items
	}
	out := make([]store.Title, 0, len(items))
	for i := range items {
		if v.allows(&items[i]) {
			out = append(out, items[i])
		}
	}
	return out
}

// filterSources retire les versions publiées dans une catégorie interdite au compte.
func (v viewer) filterSources(srcs []movieSource) []movieSource {
	if len(v.denied) == 0 {
		return srcs
	}
	out := srcs[:0:0]
	for _, s := range srcs {
		if !v.denied[s.Category] {
			out = append(out, s)
		}
	}
	return out
}

// allowsChannel indique si le compte peut voir et regarder cette chaîne.
func (v viewer) allowsChannel(c store.Channel) bool {
	if v.maxAge > 0 && !kidsChannel(c.Category, c.Name) {
		return false
	}
	return !v.rights.NoLive && !v.denied[c.Category]
}

// restricted : un filtrage est nécessaire (droits du compte ou profil enfant).
func (v viewer) restricted() bool { return v.rights.Restricted() || v.maxAge > 0 }
