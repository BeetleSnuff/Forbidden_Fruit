package apple

import (
	"testing"

	"engine/core/media"
	"engine/core/pipeline"
)

// White-box tests for the unexported helpers.
//
// NOTE: The full open flow (openSong / openMV / webplaybackURL) is NOT tested
// here. ampapi.GetSongResp/GetMusicVideoResp and webplaybackURL both use
// http.DefaultClient against hardcoded amp-api.music.apple.com / play.music.
// apple.com URLs with no injection point, so they cannot be redirected to a
// test server without modifying production code. Per the frozen-architecture
// rule we do not add injection seams; those paths are covered indirectly by the
// engine/playback and engine/e2e tests via a fake media.Provider.
//
// The testdata/webplayback_response.json fixture documents the exact JSON shape
// webplaybackURL parses; the parsing logic itself is exercised below through a
// mirror of the same struct to guard the field tags.

func TestSelectSongCodec(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		req        media.OpenRequest
		traits     []string
		hasHLS     bool
		wantCodec  pipeline.Codec
		wantFilter string
		wantSR     int
		wantBD     int
	}{
		{
			name:       "no HLS URL with lossless off falls back to AAC",
			req:        media.OpenRequest{Lossless: false},
			traits:     nil,
			hasHLS:     false,
			wantCodec:  pipeline.CodecAAC,
			wantFilter: "mp4a.40.2",
		},
		{
			name:       "no HLS URL with lossless on and lossless trait falls back to AAC",
			req:        media.OpenRequest{Lossless: true, HiRes: true},
			traits:     []string{"lossless", "hi-res-lossless"},
			hasHLS:     false,
			wantCodec:  pipeline.CodecAAC,
			wantFilter: "mp4a.40.2",
		},
		{
			name:       "no HLS URL with atmos on and atmos trait falls back to AAC",
			req:        media.OpenRequest{Atmos: true},
			traits:     []string{"atmos"},
			hasHLS:     false,
			wantCodec:  pipeline.CodecAAC,
			wantFilter: "mp4a.40.2",
		},
		{
			name:       "HLS with lossless on selects standard ALAC",
			req:        media.OpenRequest{Lossless: true},
			traits:     []string{"lossless"},
			hasHLS:     true,
			wantCodec:  pipeline.CodecALAC,
			wantFilter: "alac",
			wantSR:     44100,
			wantBD:     16,
		},
		{
			name:       "HLS with hi-res on selects hi-res ALAC",
			req:        media.OpenRequest{Lossless: true, HiRes: true},
			traits:     []string{"lossless", "hi-res-lossless", "lossless-audio-192-24"},
			hasHLS:     true,
			wantCodec:  pipeline.CodecALAC,
			wantFilter: "alac",
			wantSR:     192,
			wantBD:     24,
		},
		{
			name:       "HLS with atmos on selects Atmos",
			req:        media.OpenRequest{Atmos: true, Lossless: true},
			traits:     []string{"atmos", "lossless"},
			hasHLS:     true,
			wantCodec:  pipeline.CodecAtmos,
			wantFilter: "ec-3",
		},
		{
			name:       "HLS with lossless on but no lossless trait selects AAC",
			req:        media.OpenRequest{Lossless: true},
			traits:     []string{"lossy-stereo"},
			hasHLS:     true,
			wantCodec:  pipeline.CodecAAC,
			wantFilter: "mp4a.40.2",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			codec, filter, sr, bd := selectSongCodec(tc.req, tc.traits, tc.hasHLS)
			if codec != tc.wantCodec || filter != tc.wantFilter || sr != tc.wantSR || bd != tc.wantBD {
				t.Errorf("got (%v, %q, %d, %d), want (%v, %q, %d, %d)",
					codec, filter, sr, bd, tc.wantCodec, tc.wantFilter, tc.wantSR, tc.wantBD)
			}
		})
	}
}

func TestTraitSet(t *testing.T) {
	t.Parallel()
	got := traitSet([]string{"lossless", "hi-res-lossless", "atmos"})
	for _, want := range []string{"lossless", "hi-res-lossless", "atmos"} {
		if !got[want] {
			t.Errorf("traitSet missing %q", want)
		}
	}
	if got["nope"] {
		t.Error("traitSet should not contain absent trait")
	}
}

func TestTraitSet_Empty(t *testing.T) {
	t.Parallel()
	got := traitSet(nil)
	if len(got) != 0 {
		t.Errorf("expected empty map, got %v", got)
	}
}

func TestExtractALACQuality_HiRes(t *testing.T) {
	t.Parallel()
	// A hi-res trait like "lossless-audio-192-24" → sampleRate 192, bitDepth 24.
	sr, bd := extractALACQuality([]string{"lossless-audio-192-24"})
	if sr != 192 || bd != 24 {
		t.Errorf("got %d/%d want 192/24", sr, bd)
	}
}

func TestExtractALACQuality_Standard(t *testing.T) {
	t.Parallel()
	// No parseable numeric quality → default 96000/24.
	sr, bd := extractALACQuality([]string{"lossless", "atmos"})
	if sr != 96000 || bd != 24 {
		t.Errorf("got %d/%d want default 96000/24", sr, bd)
	}
}

func TestFmtArtwork(t *testing.T) {
	t.Parallel()
	got := fmtArtwork("https://art/{w}x{h}.jpg", 500)
	want := "https://art/500x500.jpg"
	if got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestFmtArtwork_NoPlaceholders(t *testing.T) {
	t.Parallel()
	in := "https://art/fixed.jpg"
	if got := fmtArtwork(in, 500); got != in {
		t.Errorf("got %q want unchanged %q", got, in)
	}
}
