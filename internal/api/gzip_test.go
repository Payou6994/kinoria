package api

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompress(t *testing.T) {
	big := strings.Repeat(`{"name":"Kinoria"}`, 500)
	h := compress(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/home":
			writeJSON(w, big)
		case "/api/live/1/stream":
			w.Header().Set("Content-Type", "video/mp4")
			w.Write([]byte("VIDEO"))
		case "/api/empty":
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	get := func(path, enc string) *http.Response {
		req := httptest.NewRequest("GET", path, nil)
		if enc != "" {
			req.Header.Set("Accept-Encoding", enc)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Result()
	}
	resp := get("/api/home", "gzip, br")
	if resp.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("JSON not compressed: %v", resp.Header)
	}
	zr, err := gzip.NewReader(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(zr)
	if !strings.Contains(string(b), "Kinoria") {
		t.Fatal("wrong decompressed content")
	}
	if r := get("/api/home", ""); r.Header.Get("Content-Encoding") != "" {
		t.Fatal("compressed without Accept-Encoding")
	}
	if r := get("/api/live/1/stream", "gzip"); r.Header.Get("Content-Encoding") != "" {
		t.Fatal("video stream compressed")
	}
	if r := get("/api/empty", "gzip"); r.StatusCode != http.StatusNoContent || r.Header.Get("Content-Encoding") != "" {
		t.Fatalf("204: %d %v", r.StatusCode, r.Header)
	}
}
