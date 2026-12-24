package contract

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The page hands playback to the native players as JSON (web useNativePlayback.ts, useNativeLive.ts), and they answer with a
// result (NativeResult in web/src/device.ts). Nothing checked these fields across the three languages:
// a renamed key silently broke the resume point or the next episode.

// iosIgnores: fields the iOS player does not use on purpose.
var iosIgnores = map[string]bool{
	"frameRate": true, // the display rate is chosen by the system (AVDisplayManager), not by the app
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(path)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// readAll: the files matching pattern, one after the other.
func readAll(t *testing.T, pattern string) string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("..", "..", filepath.FromSlash(pattern)))
	if err != nil || len(paths) == 0 {
		t.Fatalf("%s: no file (%v)", pattern, err)
	}
	var b strings.Builder
	for _, p := range paths {
		src, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(src)
		b.WriteByte('\n')
	}
	return b.String()
}

// pageFields: keys of the objects passed to JSON.stringify in native.play(…), « key: value » or « key, » alone.
func pageFields(t *testing.T, path string) []string {
	src := read(t, path)
	i := strings.Index(src, "native.play(")
	if i < 0 {
		t.Fatalf("%s: native.play not found", path)
	}
	j := strings.Index(src[i:], "}),")
	if j < 0 {
		t.Fatalf("%s: end of the native.play object not found", path)
	}
	var out []string
	for _, m := range regexp.MustCompile(`(?m)^(?: {8}| {10})(\w+)(?::|,\r?$)`).FindAllStringSubmatch(src[i:i+j], -1) {
		out = append(out, m[1])
	}
	if len(out) < 5 {
		t.Fatalf("%s: only %d fields read", path, len(out))
	}
	return out
}

func TestNativePlayerContract(t *testing.T) {
	// Each player is split into several files: its whole source is read.
	kotlin := readAll(t, "tv/app/src/main/java/app/kinoria/tv/*.kt")
	swift := readAll(t, "ios/Kinoria/*.swift")
	keys := regexp.MustCompile(`case ([^\n]+(?:\n\s+[^\n]+)?)\n\s+}`).FindStringSubmatch(swift[strings.Index(swift, "enum CodingKeys"):])
	if keys == nil {
		t.Fatal("iOS CodingKeys not found")
	}
	iosKeys := map[string]bool{}
	for _, k := range strings.FieldsFunc(keys[1], func(r rune) bool { return r == ',' || r == ' ' || r == '\n' }) {
		iosKeys[k] = true
	}
	for _, page := range []string{"web/src/components/useNativePlayback.ts", "web/src/components/useNativeLive.ts"} {
		for _, f := range pageFields(t, page) {
			if !regexp.MustCompile(`opt\w*\("` + f + `"`).MatchString(kotlin) {
				t.Errorf("%s sends %q, never read by the Android player", page, f)
			}
			if !iosKeys[f] && !iosIgnores[f] {
				t.Errorf("%s sends %q, missing from the iOS player's CodingKeys", page, f)
			}
		}
	}

	// Results: every key a native player returns is one the page knows.
	device := read(t, "web/src/device.ts")
	result := device[strings.Index(device, "interface NativeResult"):]
	result = result[:strings.Index(result, "}")]
	live := read(t, "web/src/components/useNativeLive.ts")
	known := func(k string) bool {
		return strings.Contains(result, k+"?:") || strings.Contains(live, k+"?:")
	}
	for _, m := range regexp.MustCompile(`JSONObject\(\)\.put\("(\w+)"`).FindAllStringSubmatch(kotlin, -1) {
		if !known(m[1]) {
			t.Errorf("the Android player returns %q, unknown to the page", m[1])
		}
	}
	for _, m := range regexp.MustCompile(`(?:result\["(\w+)"\]|extra: \["(\w+)")`).FindAllStringSubmatch(swift, -1) {
		k := m[1] + m[2]
		if !known(k) {
			t.Errorf("the iOS player returns %q, unknown to the page", k)
		}
	}

	// Native features: every name an app announces is one the page knows, and every name the page knows
	// is announced by at least one app.
	listed := func(src, marker, close string) []string {
		i := strings.Index(src, marker)
		if i < 0 {
			t.Fatalf("feature list %q not found", marker)
		}
		end := strings.Index(src[i:], close)
		var out []string
		for _, m := range regexp.MustCompile(`"(\w+)"`).FindAllStringSubmatch(src[i:i+end], -1) {
			out = append(out, m[1])
		}
		return out
	}
	pageFeatures := map[string]bool{}
	for _, f := range listed(device, "NATIVE_FEATURES = [", "]") {
		pageFeatures[f] = true
	}
	announced := map[string]bool{}
	for app, list := range map[string][]string{"Android": listed(kotlin, "APP_FEATURES = listOf(", ")"), "iOS": listed(swift, "appFeatures = [", "]")} {
		for _, f := range list {
			announced[f] = true
			if !pageFeatures[f] {
				t.Errorf("the %s app announces %q, unknown to the page (NATIVE_FEATURES)", app, f)
			}
		}
	}
	for f := range pageFeatures {
		if !announced[f] {
			t.Errorf("the page knows %q, announced by no app", f)
		}
	}
}
