package store

import "math"

// MediaKind values recorded on non-text ledger rows.
const (
	MediaKindImage         = "image"
	MediaKindSpeech        = "speech"
	MediaKindTranscription = "transcription"
	MediaKindVideo         = "video"
)

// MediaUnit values paired with MediaQty on non-text ledger rows.
const (
	MediaUnitImage     = "image"
	MediaUnitSecond    = "second"
	MediaUnitCharacter = "character"
	MediaUnitVideo     = "video"
)

// Disclosed deterministic conversion rates for equivalent tokens (v1).
// Raw engine-reported prompt_tokens and completion_tokens stay untouched; equivalent_tokens is
// recorded separately only when a media engine reports no token counts of its own.
const (
	EquivalentFormulaVersion = "v1"
	EqTokensPerImage         = 1500
	EqTokensPerVideo         = 15000
	EqTokensPerAudioSecond   = 30
	EqCharsPerToken          = 4
	maxEquivalentTokens      = 10_000_000
)

// EquivalentFormula describes the published conversion table used to derive equivalent_tokens
// from measured media units.
type EquivalentFormula struct {
	Version             string `json:"version"`
	ImageTokens         int    `json:"image_tokens"`
	VideoTokens         int    `json:"video_tokens"`
	AudioSecondTokens   int    `json:"audio_second_tokens"`
	SpeechCharsPerToken int    `json:"speech_chars_per_token"`
}

// CurrentEquivalentFormula returns the active disclosed conversion table.
func CurrentEquivalentFormula() EquivalentFormula {
	return EquivalentFormula{
		Version:             EquivalentFormulaVersion,
		ImageTokens:         EqTokensPerImage,
		VideoTokens:         EqTokensPerVideo,
		AudioSecondTokens:   EqTokensPerAudioSecond,
		SpeechCharsPerToken: EqCharsPerToken,
	}
}

// RoundTenth rounds v to one decimal place (used for audio seconds).
func RoundTenth(v float64) float64 {
	return math.Round(v*10) / 10
}

// EquivalentTokensFor computes the disclosed v1 equivalent token count for a factual media
// measurement, returning nil when unit is unrecognized or qty is non-positive / non-finite.
func EquivalentTokensFor(unit string, qty float64) *int {
	if math.IsNaN(qty) || math.IsInf(qty, 0) || qty <= 0 {
		return nil
	}
	var f float64
	switch unit {
	case MediaUnitImage:
		f = math.Round(qty * EqTokensPerImage)
	case MediaUnitVideo:
		f = math.Round(qty * EqTokensPerVideo)
	case MediaUnitSecond:
		f = math.Round(qty * EqTokensPerAudioSecond)
	case MediaUnitCharacter:
		f = math.Ceil(qty / EqCharsPerToken)
	default:
		return nil
	}
	if f >= float64(maxEquivalentTokens) {
		n := maxEquivalentTokens
		return &n
	}
	n := int(f)
	if n < 1 {
		n = 1
	}
	return &n
}
