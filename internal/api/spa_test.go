package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

// A page kept open during an update asks for scripts that no longer exist: they are missing (404), not the home page,
// which the browser would refuse as a script. The interface's own routes still get the page.
func TestSPAMissingAsset(t *testing.T) {
	h := spa(fstest.MapFS{"index.html": {Data: []byte("page")}, "assets/a-1.js": {Data: []byte("js")}})
	for path, want := range map[string]int{"/assets/a-1.js": 200, "/assets/Player-old.js": 404, "/lecture/12": 200} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != want {
			t.Errorf("%s: %d, want %d", path, w.Code, want)
		}
	}
}
