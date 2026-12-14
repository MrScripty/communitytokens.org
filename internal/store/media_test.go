package store

import (
	"math"
	"path/filepath"
	"testing"
	"time"
)

func TestEquivalentTokensFor(t *testing.T) {
	cases := []struct {
		unit string
		qty  float64
		want int
		ok   bool
	}{
		{MediaUnitImage, 1, 1500, true},
		{MediaUnitImage, 3, 4500, true},
		{MediaUnitVideo, 1, 15000, true},
		{MediaUnitVideo, 2, 30000, true},
		{MediaUnitSecond, 5.4, 162, true},
		{MediaUnitSecond, 164.0, 4920, true},
		{MediaUnitSecond, 0.01, 1, true}, // minimum 1 for positive duration
		{MediaUnitCharacter, 1, 1, true},
		{MediaUnitCharacter, 4, 1, true},
		{MediaUnitCharacter, 5, 2, true},
		{MediaUnitCharacter, 400, 100, true},
		{MediaUnitImage, 1e20, maxEquivalentTokens, true}, // huge float clamps cleanly without int overflow
		{MediaUnitImage, 0, 0, false},
		{MediaUnitImage, -1, 0, false},
		{MediaUnitSecond, math.NaN(), 0, false},
		{MediaUnitSecond, math.Inf(1), 0, false},
		{"unknown", 10, 0, false},
	}
	for _, tc := range cases {
		got := EquivalentTokensFor(tc.unit, tc.qty)
		if !tc.ok {
			if got != nil {
				t.Errorf("EquivalentTokensFor(%q, %v) = %d, want nil", tc.unit, tc.qty, *got)
			}
			continue
		}
		if got == nil || *got != tc.want {
			t.Errorf("EquivalentTokensFor(%q, %v) = %v, want %d", tc.unit, tc.qty, got, tc.want)
		}
	}
}

func TestUsageMediaPersistenceAndTotals(t *testing.T) {
	ctx := t.Context()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "ct.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	now := time.Date(2026, 12, 13, 18, 0, 0, 0, time.UTC)
	if err := st.InsertBox(ctx, Box{Name: "media-box", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertKey(ctx, Key{ID: "key_u1", Label: "aaa111", Hash: "h1", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}

	pTok, cTok := 100, 50
	imgQty := 2.0
	audioQty := 164.0
	speechQty := 5.4
	if err := st.InsertUsage(ctx, Usage{
		ID: "u-chat", TS: now.Add(time.Second), Box: "media-box", KeyID: "key_u1", Model: "qwen4",
		PromptTokens: &pTok, CompletionTokens: &cTok, DurationMS: 500, Status: 200,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertUsage(ctx, Usage{
		ID: "u-img", TS: now.Add(2 * time.Second), Box: "media-box", KeyID: "key_u1", Model: "z-image-turbo",
		DurationMS: 4000, Status: 200,
		MediaKind: MediaKindImage, MediaUnit: MediaUnitImage, MediaQty: &imgQty,
		EquivalentTokens: EquivalentTokensFor(MediaUnitImage, imgQty),
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertUsage(ctx, Usage{
		ID: "u-stt", TS: now.Add(3 * time.Second), Box: "media-box", KeyID: "key_u1", Model: "whisper",
		DurationMS: 3700, Status: 200,
		MediaKind: MediaKindTranscription, MediaUnit: MediaUnitSecond, MediaQty: &audioQty,
		EquivalentTokens: EquivalentTokensFor(MediaUnitSecond, audioQty),
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertUsage(ctx, Usage{
		ID: "u-tts", TS: now.Add(4 * time.Second), Box: "media-box", KeyID: "key_u1", Model: "kokoro",
		DurationMS: 900, Status: 200,
		MediaKind: MediaKindSpeech, MediaUnit: MediaUnitSecond, MediaQty: &speechQty,
		EquivalentTokens: EquivalentTokensFor(MediaUnitSecond, speechQty),
	}); err != nil {
		t.Fatal(err)
	}
	// Compressed speech: the request's characters, with no seconds to add.
	charQty := 1000.0
	if err := st.InsertUsage(ctx, Usage{
		ID: "u-tts-mp3", TS: now.Add(1500 * time.Millisecond), Box: "media-box", KeyID: "key_u1", Model: "kokoro",
		DurationMS: 800, Status: 200,
		MediaKind: MediaKindSpeech, MediaUnit: MediaUnitCharacter, MediaQty: &charQty,
		EquivalentTokens: EquivalentTokensFor(MediaUnitCharacter, charQty),
	}); err != nil {
		t.Fatal(err)
	}
	vidQty := 1.0
	if err := st.InsertUsage(ctx, Usage{
		ID: "u-vid", TS: now.Add(2500 * time.Millisecond), Box: "media-box", KeyID: "key_u1", Model: "wan2.1",
		DurationMS: 90000, Status: 200,
		MediaKind: MediaKindVideo, MediaUnit: MediaUnitVideo, MediaQty: &vidQty,
		EquivalentTokens: EquivalentTokensFor(MediaUnitVideo, vidQty),
	}); err != nil {
		t.Fatal(err)
	}
	// Failed 503 media row must not count toward totals.
	if err := st.InsertUsage(ctx, Usage{
		ID: "u-fail", TS: now.Add(5 * time.Second), Box: "media-box", KeyID: "key_u1", Model: "z-image-turbo",
		DurationMS: 100, Status: 503,
	}); err != nil {
		t.Fatal(err)
	}

	rows, err := st.LedgerRows(ctx, 10, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 7 {
		t.Fatalf("got %d rows, want 7", len(rows))
	}
	// Newest non-failed row is u-tts (index 1).
	tts := rows[1]
	if tts.MediaKind != MediaKindSpeech || tts.MediaUnit != MediaUnitSecond || tts.MediaQty == nil || *tts.MediaQty != 5.4 {
		t.Fatalf("tts row media fields: %+v", tts)
	}
	if tts.PromptTokens != nil || tts.CompletionTokens != nil {
		t.Fatalf("tts raw tokens must stay nil, got %v/%v", tts.PromptTokens, tts.CompletionTokens)
	}
	if tts.EquivalentTokens == nil || *tts.EquivalentTokens != 162 {
		t.Fatalf("tts equivalent tokens = %v, want 162", tts.EquivalentTokens)
	}

	tot, err := st.BoxTotal(ctx, "media-box")
	if err != nil {
		t.Fatal(err)
	}
	wantEq := int64(3000 + 15000 + 4920 + 162 + 250)
	if tot.Requests != 6 || tot.PromptTokens != 100 || tot.CompletionTokens != 50 ||
		tot.Images != 2 || tot.Videos != 1 || RoundTenth(tot.AudioSeconds) != 169.4 || tot.EquivalentTokens != wantEq {
		t.Fatalf("BoxTotal: %+v (want req=6 pt=100 ct=50 img=2 vid=1 audio=169.4 eq=%d)", tot, wantEq)
	}

	lt, err := st.LedgerTotals(ctx, false)
	if err != nil || len(lt) != 1 || lt[0].Images != 2 || lt[0].Videos != 1 || RoundTenth(lt[0].AudioSeconds) != 169.4 || lt[0].EquivalentTokens != wantEq {
		t.Fatalf("LedgerTotals: %+v %v", lt, err)
	}

	// Seconds transcribed count transcription rows alone: the 5.4 s of speech stays out.
	if tot.TranscribedSeconds != 164 || lt[0].TranscribedSeconds != 164 {
		t.Fatalf("transcribed seconds: BoxTotal %v, LedgerTotals %v; want 164", tot.TranscribedSeconds, lt[0].TranscribedSeconds)
	}
	since, err := st.LedgerTotalsSince(ctx, now, false)
	if err != nil || len(since) != 1 || since[0].TranscribedSeconds != 164 || since[0].Images != 2 || since[0].Videos != 1 {
		t.Fatalf("LedgerTotalsSince: %+v %v", since, err)
	}
	all, err := st.BoxTotals(ctx)
	if err != nil || all["media-box"].TranscribedSeconds != 164 || all["media-box"].Videos != 1 {
		t.Fatalf("BoxTotals: %+v %v", all, err)
	}

	// Speech characters have a total of their own, so the equivalent tokens of compressed speech
	// show beside the unit they came from.
	if tot.SpeechCharacters != 1000 || lt[0].SpeechCharacters != 1000 || since[0].SpeechCharacters != 1000 ||
		all["media-box"].SpeechCharacters != 1000 {
		t.Fatalf("speech characters: BoxTotal %d, LedgerTotals %d, LedgerTotalsSince %d, BoxTotals %d; want 1000",
			tot.SpeechCharacters, lt[0].SpeechCharacters, since[0].SpeechCharacters, all["media-box"].SpeechCharacters)
	}
}
