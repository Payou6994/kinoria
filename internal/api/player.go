package api

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
)

// playerID tells the device a playback request comes from. Kinoria's page sends its own identifier (?player=), the
// same after a change of network; a third-party player is known by its address and its application. Shortened hash:
// it goes into the playback keys, whatever was sent.
func playerID(r *http.Request) string {
	id := r.URL.Query().Get("player")
	if id == "" {
		id = clientIP(r) + "|" + r.UserAgent()
	}
	h := sha256.Sum256([]byte(id))
	return hex.EncodeToString(h[:6])
}

// playbackKey names the playback of a film or a series by one device, to reserve the provider's connection: the same
// device asking again (seek, next episode) keeps it, while another device, even of the same account, would open a
// second connection (a film is not shared like a channel) and must find a free one.
func playbackKey(r *http.Request, kind string, title int64) string {
	return fmt.Sprintf("%s:%d:%s", kind, title, playerID(r))
}
