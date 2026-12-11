package play

import "math"

// Pages of credits told from scenes by a small learned model (ticket #274): a logistic regression on the statistics
// ffmpeg gives of each key frame (signalstats, 0-255), trained by cmd/creditsmodel on pictures checked by hand
// (internal/play/testdata/credits_frames.csv). Its coefficients are in credits_model.go, written by the tool.

// Frame statistics a picture is judged on, as signalstats names them.
var creditsStatKeys = []string{"YMIN", "YLOW", "YAVG", "YHIGH", "YMAX", "SATAVG", "SATHIGH"}

// CreditsFeatureNames names the model's inputs, in order (CreditsFeatures).
var CreditsFeatureNames = []string{"high", "avg", "low", "max", "sat", "sathigh", "high*sat"}

// CreditsFeatures turns a frame's statistics (keyed as signalstats names them) into the model's inputs: levels above
// the picture's black (16 on 0-255, or its darkest pixel when darker), the brightest pixel and the colour.
func CreditsFeatures(stat map[string]float64) []float64 {
	black := max(stat["YMIN"], 16)
	high := stat["YHIGH"] - black
	sat := stat["SATAVG"]
	return []float64{high, stat["YAVG"] - black, stat["YLOW"] - black, stat["YMAX"] / 255, sat, stat["SATHIGH"], high * sat}
}

// CreditsProbability is the model's probability that a frame is a page of credits.
func CreditsProbability(f []float64) float64 {
	z := creditsModel.Bias
	for i, x := range f {
		z += creditsModel.Weights[i] * (x - creditsModel.Mean[i]) / creditsModel.Scale[i]
	}
	return 1 / (1 + math.Exp(-z))
}

// CreditsModel holds a trained model's coefficients (inputs standardised by Mean and Scale).
type CreditsModel struct {
	Bias                 float64
	Weights, Mean, Scale []float64
	// Sure and Likely: probabilities above which a frame is surely / likely a page of credits (creditsSpans).
	Sure, Likely float64
}
