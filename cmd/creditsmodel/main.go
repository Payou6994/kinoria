// Command creditsmodel builds the model that tells pages of credits from scenes (ticket #274).
//
//	go run ./cmd/creditsmodel extract -labels labels.csv -dumps DIR -out internal/play/testdata/credits_frames.csv
//	go run ./cmd/creditsmodel train -data internal/play/testdata/credits_frames.csv -out internal/play/credits_model.go
//
// extract turns ffmpeg's frame statistics around end credits checked by hand into labelled rows. labels.csv has one
// line per dump: dump file name (without .txt), series, episode, second the credits start at, kind ("pages": credits
// on a plain background, used to train; anything else, such as "overlay" for credits over the picture: kept apart).
// train fits a logistic regression, measures it series by series (each series left out of its own training), compares
// it with the thresholds set by hand before it, and writes the coefficients.
package main

import (
	"bufio"
	"encoding/csv"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"kinoria/internal/play"
)

var statKeys = []string{"YMIN", "YLOW", "YAVG", "YHIGH", "YMAX", "SATAVG", "SATHIGH"}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: creditsmodel extract|train …")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "extract":
		err = extract(os.Args[2:])
	case "train":
		err = train(os.Args[2:])
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

var (
	frameTime = regexp.MustCompile(`pts_time:(-?[\d.]+)`)
	frameStat = regexp.MustCompile(`lavfi\.signalstats\.([A-Z]+)=([\d.]+)`)
	dumpStart = regexp.MustCompile(`_(\d+)$`)
)

func extract(args []string) error {
	fs := flag.NewFlagSet("extract", flag.ExitOnError)
	labels := fs.String("labels", "", "labels CSV")
	dumps := fs.String("dumps", "", "folder of ffmpeg statistics dumps")
	out := fs.String("out", "", "CSV to write")
	_ = fs.Parse(args)
	lf, err := os.Open(*labels)
	if err != nil {
		return err
	}
	defer lf.Close()
	rows, err := csv.NewReader(lf).ReadAll()
	if err != nil {
		return err
	}
	of, err := os.Create(*out)
	if err != nil {
		return err
	}
	defer of.Close()
	w := csv.NewWriter(of)
	_ = w.Write(append([]string{"series", "episode", "credits", "kind", "t", "label"}, statKeys...))
	for _, l := range rows {
		if len(l) < 5 || strings.HasPrefix(l[0], "#") {
			continue
		}
		credits, _ := strconv.ParseFloat(l[3], 64)
		m := dumpStart.FindStringSubmatch(l[0])
		if m == nil {
			return fmt.Errorf("%s: no start second in the dump name", l[0])
		}
		at, _ := strconv.ParseFloat(m[1], 64)
		f, err := os.Open(filepath.Join(*dumps, l[0]+".txt"))
		if err != nil {
			return err
		}
		t := -1.0
		stat := map[string]float64{}
		flush := func() {
			if t < 0 || len(stat) < len(statKeys) {
				return
			}
			abs := at + t
			label := "-1"
			if l[4] == "pages" {
				switch {
				case abs >= credits+5:
					label = "1"
				case abs <= credits-5:
					label = "0"
				default:
					label = "-2" // too close to the start to be sure which side it is on: measured, not learned
				}
			}
			rec := []string{l[1], l[2], l[3], l[4], strconv.FormatFloat(abs, 'f', 2, 64), label}
			for _, k := range statKeys {
				rec = append(rec, strconv.FormatFloat(stat[k], 'f', 2, 64))
			}
			_ = w.Write(rec)
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := sc.Text()
			if mm := frameTime.FindStringSubmatch(line); mm != nil {
				flush()
				t, _ = strconv.ParseFloat(mm[1], 64)
				stat = map[string]float64{}
				continue
			}
			if mm := frameStat.FindStringSubmatch(line); mm != nil && t >= 0 {
				stat[mm[1]], _ = strconv.ParseFloat(mm[2], 64)
			}
		}
		flush()
		f.Close()
	}
	w.Flush()
	return w.Error()
}

// frame is one labelled key frame.
type frame struct {
	series, episode, kind string
	credits, t            float64
	label                 int
	stat                  map[string]float64
	x                     []float64
}

func load(path string) ([]frame, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		return nil, err
	}
	var out []frame
	for _, r := range rows[1:] {
		fr := frame{series: r[0], episode: r[1], kind: r[3], stat: map[string]float64{}}
		fr.credits, _ = strconv.ParseFloat(r[2], 64)
		fr.t, _ = strconv.ParseFloat(r[4], 64)
		fr.label, _ = strconv.Atoi(r[5])
		for i, k := range statKeys {
			fr.stat[k], _ = strconv.ParseFloat(r[6+i], 64)
		}
		fr.x = play.CreditsFeatures(fr.stat)
		out = append(out, fr)
	}
	return out, nil
}

type model struct {
	bias          float64
	w, mean, scal []float64
}

func (m model) prob(x []float64) float64 {
	z := m.bias
	for i, v := range x {
		z += m.w[i] * (v - m.mean[i]) / m.scal[i]
	}
	return 1 / (1 + math.Exp(-z))
}

// fit trains a logistic regression by gradient descent (inputs standardised, L2 penalty, classes weighted alike).
func fit(frames []frame) model {
	n := len(play.CreditsFeatureNames)
	m := model{w: make([]float64, n), mean: make([]float64, n), scal: make([]float64, n)}
	for i := range n {
		var s, s2 float64
		for _, f := range frames {
			s += f.x[i]
		}
		m.mean[i] = s / float64(len(frames))
		for _, f := range frames {
			d := f.x[i] - m.mean[i]
			s2 += d * d
		}
		m.scal[i] = math.Max(math.Sqrt(s2/float64(len(frames))), 1e-6)
	}
	var pos float64
	for _, f := range frames {
		pos += float64(f.label)
	}
	wPos, wNeg := 0.5/pos, 0.5/(float64(len(frames))-pos)
	const rate, l2 = 0.5, 1e-3
	for range 4000 {
		gb := 0.0
		gw := make([]float64, n)
		for _, f := range frames {
			p := m.prob(f.x)
			cw := wNeg
			if f.label == 1 {
				cw = wPos
			}
			e := cw * (p - float64(f.label))
			gb += e
			for i, v := range f.x {
				gw[i] += e * (v - m.mean[i]) / m.scal[i]
			}
		}
		m.bias -= rate * gb
		for i := range m.w {
			m.w[i] -= rate * (gw[i] + l2*m.w[i])
		}
	}
	return m
}

// endStart reads where an episode's end credits start from its frames' probabilities, as the server does: stretches
// of credits start on a sure frame and go on with likely ones (25 s apart at most); the last one, at least 20 s long
// and reaching the end of what was measured (to within 40 s), is the end credits.
func endStart(frames []frame, sure, likely func(frame) bool) (float64, bool) {
	sort.Slice(frames, func(i, j int) bool { return frames[i].t < frames[j].t })
	type span struct{ s, e float64 }
	var spans []span
	for _, f := range frames {
		if n := len(spans); n > 0 && likely(f) && f.t-spans[n-1].e <= 25 {
			spans[n-1].e = f.t
			continue
		}
		if sure(f) {
			spans = append(spans, span{f.t, f.t})
		}
	}
	if len(spans) == 0 || len(frames) == 0 {
		return 0, false
	}
	last, end := spans[len(spans)-1], frames[len(frames)-1].t
	if last.e >= end-40 && last.e-last.s >= 20 {
		return last.s, true
	}
	return 0, false
}

// rule is the hand-set rule the model replaces (play.creditsPage before ticket #274), for comparison.
func rule(f frame) (sure, likely bool) {
	black := math.Max(f.stat["YMIN"], 16)
	high, avg, sat := f.stat["YHIGH"], f.stat["YAVG"], f.stat["SATAVG"]
	sure = high <= black+4
	return sure, sure || (sat <= 1.6 && avg <= black+14 && high <= black+34)
}

type episodeKey struct{ series, episode string }

func byEpisode(frames []frame) map[episodeKey][]frame {
	out := map[episodeKey][]frame{}
	for _, f := range frames {
		k := episodeKey{f.series, f.episode}
		out[k] = append(out[k], f)
	}
	return out
}

// right: the end credits are found within 12 s of where they really start (key frames may be 10 s apart).
func right(frames []frame, sure, likely func(frame) bool) (bool, float64) {
	got, ok := endStart(frames, sure, likely)
	return ok && math.Abs(got-frames[0].credits) <= 12, got
}

func train(args []string) error {
	fs := flag.NewFlagSet("train", flag.ExitOnError)
	data := fs.String("data", "", "labelled frames CSV")
	out := fs.String("out", "", "Go file to write")
	_ = fs.Parse(args)
	all, err := load(*data)
	if err != nil {
		return err
	}
	var training []frame
	seriesSet := map[string]bool{}
	var measured []frame // every frame of the "pages" episodes, those near the start of the credits included
	for _, f := range all {
		if f.kind != "pages" {
			continue
		}
		measured = append(measured, f)
		seriesSet[f.series] = true
		if f.label >= 0 {
			training = append(training, f)
		}
	}
	var series []string
	for s := range seriesSet {
		series = append(series, s)
	}
	sort.Strings(series)

	// Series left out of their own training: probabilities of each frame by a model that never saw its series.
	kindOf := os.Getenv("CREDITS_MODEL") // "tree": a small decision tree instead of the regression (comparison)
	cv := map[*frame]float64{}
	for _, s := range series {
		var rest []frame
		for _, f := range training {
			if f.series != s {
				rest = append(rest, f)
			}
		}
		var predict func([]float64) float64
		if kindOf == "tree" {
			predict = growTree(rest, 3).predict
		} else {
			predict = fit(rest).prob
		}
		for i := range measured {
			if measured[i].series == s {
				cv[&measured[i]] = predict(measured[i].x)
			}
		}
	}
	probs := map[episodeKey]map[float64]float64{}
	for i := range measured {
		f := &measured[i]
		k := episodeKey{f.series, f.episode}
		if probs[k] == nil {
			probs[k] = map[float64]float64{}
		}
		probs[k][f.t] = cv[f]
	}
	eps := byEpisode(measured)
	keys := make([]episodeKey, 0, len(eps))
	for k := range eps {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		return keys[i].series < keys[j].series || keys[i].series == keys[j].series && keys[i].episode < keys[j].episode
	})
	score := func(sureP, likelyP float64) int {
		n := 0
		for _, k := range keys {
			p := probs[k]
			if ok, _ := right(eps[k], func(f frame) bool { return p[f.t] >= sureP }, func(f frame) bool { return p[f.t] >= likelyP }); ok {
				n++
			}
		}
		return n
	}
	bestSure, bestLikely, best := 0.9, 0.5, -1
	for _, s := range []float64{0.5, 0.6, 0.7, 0.8, 0.9, 0.95, 0.98} {
		for _, l := range []float64{0.2, 0.3, 0.4, 0.5, 0.6, 0.7, 0.8} {
			if l > s {
				continue
			}
			if n := score(s, l); n > best {
				bestSure, bestLikely, best = s, l, n
			}
		}
	}

	ruleRight := 0
	fmt.Printf("%-10s %-8s %8s %8s %8s\n", "series", "episode", "credits", "rule", "model")
	for _, k := range keys {
		p := probs[k]
		rOK, rGot := right(eps[k], func(f frame) bool { s, _ := rule(f); return s }, func(f frame) bool { _, l := rule(f); return l })
		mOK, mGot := right(eps[k], func(f frame) bool { return p[f.t] >= bestSure }, func(f frame) bool { return p[f.t] >= bestLikely })
		if rOK {
			ruleRight++
		}
		fmt.Printf("%-10s %-8s %8.1f %7.1f%s %7.1f%s\n", k.series, k.episode, eps[k][0].credits, rGot, mark(rOK), mGot, mark(mOK))
	}
	fmt.Printf("right to within 12 s: thresholds %d/%d, model %d/%d (sure %.2f, likely %.2f, each series left out of its training)\n",
		ruleRight, len(keys), best, len(keys), bestSure, bestLikely)

	if kindOf == "tree" {
		fmt.Println(growTree(training, 3))
		return nil
	}
	final := fit(training)
	return writeModel(*out, final, bestSure, bestLikely, len(training), len(series))
}

func mark(ok bool) string {
	if ok {
		return " "
	}
	return "✗"
}

func writeModel(path string, m model, sure, likely float64, frames, series int) error {
	f := func(v []float64) string {
		var parts []string
		for _, x := range v {
			parts = append(parts, strconv.FormatFloat(x, 'g', 6, 64))
		}
		return strings.Join(parts, ", ")
	}
	src := fmt.Sprintf(`// Code generated by go run ./cmd/creditsmodel train; DO NOT EDIT.

package play

// creditsModel was trained on %d key frames of %d series (internal/play/testdata/credits_frames.csv).
// Inputs: %s.
var creditsModel = CreditsModel{
	Bias:    %s,
	Weights: []float64{%s},
	Mean:    []float64{%s},
	Scale:   []float64{%s},
	Sure:    %s,
	Likely:  %s,
}
`, frames, series, strings.Join(play.CreditsFeatureNames, ", "), strconv.FormatFloat(m.bias, 'g', 6, 64), f(m.w), f(m.mean), f(m.scal),
		strconv.FormatFloat(sure, 'g', 3, 64), strconv.FormatFloat(likely, 'g', 3, 64))
	return os.WriteFile(path, []byte(src), 0o644)
}

// node is a decision tree node: a leaf when feature < 0.
type node struct {
	feature     int
	threshold   float64
	prob        float64 // share of credits frames in the leaf
	left, right *node   // x[feature] <= threshold: left
}

func (n *node) predict(x []float64) float64 {
	for n.feature >= 0 {
		if x[n.feature] <= n.threshold {
			n = n.left
		} else {
			n = n.right
		}
	}
	return n.prob
}

// growTree fits a small decision tree (Gini impurity, classes weighted alike), depth at most depth, leaves of at least
// 20 frames.
func growTree(frames []frame, depth int) *node {
	var pos float64
	for _, f := range frames {
		pos += float64(f.label)
	}
	wPos, wNeg := 0.5/math.Max(pos, 1), 0.5/math.Max(float64(len(frames))-pos, 1)
	return grow(frames, depth, wPos, wNeg)
}

func grow(frames []frame, depth int, wPos, wNeg float64) *node {
	var p, n float64
	for _, f := range frames {
		if f.label == 1 {
			p += wPos
		} else {
			n += wNeg
		}
	}
	leaf := &node{feature: -1, prob: p / math.Max(p+n, 1e-12)}
	if depth == 0 || len(frames) < 40 || p == 0 || n == 0 {
		return leaf
	}
	gini := func(p, n float64) float64 {
		t := p + n
		if t == 0 {
			return 0
		}
		return t * (1 - (p/t)*(p/t) - (n/t)*(n/t))
	}
	best, bf, bt := gini(p, n), -1, 0.0
	for fi := range frames[0].x {
		sorted := append([]frame(nil), frames...)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i].x[fi] < sorted[j].x[fi] })
		var lp, ln float64
		for i := 0; i < len(sorted)-1; i++ {
			if sorted[i].label == 1 {
				lp += wPos
			} else {
				ln += wNeg
			}
			if i < 19 || len(sorted)-i-1 < 20 || sorted[i].x[fi] == sorted[i+1].x[fi] {
				continue
			}
			if g := gini(lp, ln) + gini(p-lp, n-ln); g < best-1e-9 {
				best, bf, bt = g, fi, (sorted[i].x[fi]+sorted[i+1].x[fi])/2
			}
		}
	}
	if bf < 0 {
		return leaf
	}
	var l, r []frame
	for _, f := range frames {
		if f.x[bf] <= bt {
			l = append(l, f)
		} else {
			r = append(r, f)
		}
	}
	return &node{feature: bf, threshold: bt, left: grow(l, depth-1, wPos, wNeg), right: grow(r, depth-1, wPos, wNeg)}
}

func (n *node) String() string {
	if n.feature < 0 {
		return fmt.Sprintf("%.2f", n.prob)
	}
	return fmt.Sprintf("(%s<=%.2f ? %s : %s)", play.CreditsFeatureNames[n.feature], n.threshold, n.left, n.right)
}
