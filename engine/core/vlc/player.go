// Package vlc wraps libvlc to play a single HTTP audio stream.
// It is used for lossless/ALAC tracks that the browser's MSE cannot handle.
package vlc

/*
#cgo LDFLAGS: -lvlc
#include <vlc/vlc.h>
#include <stdatomic.h>
#include <stdbool.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

typedef struct {
    atomic_bool failed;
} native_output_watch;

static void native_output_log(void *data, int level, const libvlc_log_t *context,
                              const char *format, va_list args)
{
    native_output_watch *watch = data;
    if (level < LIBVLC_ERROR || atomic_load(&watch->failed))
        return;
    const char *module = NULL;
    libvlc_log_get_context(context, &module, NULL, NULL);
    // ALSA can temporarily fail to report its delay during a seek.
    bool alsa_error = module && !strcmp(module, "alsa") &&
                      strncmp(format, "cannot estimate delay", sizeof("cannot estimate delay") - 1);
    if (alsa_error ||
        strstr(format, "audio output module") ||
        !strcmp(format, "module not functional") ||
        !strcmp(format, "cannot setup a resampler") ||
        !strcmp(format, "cannot setup filtering pipeline")) {
        if (atomic_exchange(&watch->failed, true))
            return;
    }
    vfprintf(stderr, format, args);
    fputc('\n', stderr);
}

static native_output_watch *watch_native_output(libvlc_instance_t *instance)
{
    native_output_watch *watch = malloc(sizeof(*watch));
    if (watch) {
        atomic_init(&watch->failed, false);
        libvlc_log_set(instance, native_output_log, watch);
    }
    return watch;
}

static bool native_output_failed(native_output_watch *watch)
{
    return atomic_load(&watch->failed);
}

static void unwatch_native_output(libvlc_instance_t *instance, native_output_watch *watch)
{
    if (watch) {
        libvlc_log_unset(instance);
        free(watch);
    }
}
*/
import "C"
import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
	"unsafe"
)

// Player is a single-track libvlc player. Only one track plays at a time;
// Load replaces the current media. Safe for concurrent use.
type Player struct {
	mu      sync.Mutex
	inst    *C.libvlc_instance_t
	mp      *C.libvlc_media_player_t
	lastURL string
	volume  int            // 0-200; default 100
	loadGen int            // incremented on each Load; goroutines compare to detect staleness
	cur     *callbackMedia // non-nil while a LoadSource media is attached
	native  *nativeOutput
}

type nativeOutput struct {
	device string
	format NativeFormat
	watch  *C.native_output_watch
}

// New creates a libvlc instance and media player.
// Returns an error if libvlc cannot be initialised (missing shared library).
func New() (*Player, error) {
	inst, mp, _, err := openPlayer("")
	if err != nil {
		return nil, err
	}
	return &Player{inst: inst, mp: mp, volume: 100}, nil
}

func openPlayer(pcm string) (*C.libvlc_instance_t, *C.libvlc_media_player_t, *C.native_output_watch, error) {
	var argv []*C.char
	if pcm != "" {
		options := []string{"--ignore-config", "--aout=alsa,none", "--alsa-audio-device=" + pcm,
			"--audio-resampler=none", "--no-audio-time-stretch", "--audio-replay-gain-mode=none",
			"--audio-filter=", "--no-volume-save", "--alsa-gain=1"}
		for _, option := range options {
			value := C.CString(option)
			defer C.free(unsafe.Pointer(value))
			argv = append(argv, value)
		}
	}
	inst := C.libvlc_new(C.int(len(argv)), unsafe.SliceData(argv))
	if inst == nil {
		return nil, nil, nil, fmt.Errorf("vlc: libvlc_new failed — is libvlc.so.5 in LD_LIBRARY_PATH?")
	}
	var watch *C.native_output_watch
	if pcm != "" {
		// VLC can initialize its output as soon as the media player is created.
		watch = C.watch_native_output(inst)
		if watch == nil {
			C.libvlc_release(inst)
			return nil, nil, nil, errors.New("vlc: could not monitor the direct ALSA output")
		}
	}
	mp := C.libvlc_media_player_new(inst)
	if mp == nil {
		C.unwatch_native_output(inst, watch)
		C.libvlc_release(inst)
		return nil, nil, nil, fmt.Errorf("vlc: libvlc_media_player_new failed")
	}
	// Stable audio identity lets the desktop mixer retain its per-app settings (from PR #1: https://github.com/Kapy2003/Kapple_Music/pull/1).
	name := C.CString("Kapple Music")
	agent := C.CString("KappleMusic/1.4.1")
	appID := C.CString("io.github.Kapy2003.KappleMusic")
	version := C.CString("1.4.1")
	icon := C.CString("kapple-music")
	C.libvlc_set_user_agent(inst, name, agent)
	C.libvlc_set_app_id(inst, appID, version, icon)
	for _, value := range []*C.char{name, agent, appID, version, icon} {
		C.free(unsafe.Pointer(value))
	}
	return inst, mp, watch, nil
}

// Load stops any current playback and starts playing url from the beginning.
func (p *Player) Load(url string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if err := p.useSystemOutputLocked(); err != nil {
		return err
	}

	cURL := C.CString(url)
	defer C.free(unsafe.Pointer(cURL))

	media := C.libvlc_media_new_location(p.inst, cURL)
	if media == nil {
		return fmt.Errorf("vlc: libvlc_media_new_location failed for %s", url)
	}
	defer C.libvlc_media_release(media)

	p.detachLocked()
	C.libvlc_media_player_set_media(p.mp, media)
	p.lastURL = url
	return p.playLocked()
}

// LoadSource stops any current playback and plays src directly through libvlc
// read/seek callbacks — no loopback HTTP. The player takes ownership of src
// and closes it when the media is replaced, stopped or the player is closed.
func (p *Player) LoadSource(src Source) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if err := p.useSystemOutputLocked(); err != nil {
		src.Abort()
		src.Close()
		return err
	}
	return p.loadSourceLocked(src)
}

// LoadNativeSource owns src regardless of the result. It reads and then
// rewinds the stream's initialization before opening the hardware output.
func (p *Player) LoadNativeSource(ctx context.Context, src Source, device string) (NativeFormat, error) {
	transferred := false
	defer func() {
		if !transferred {
			src.Abort()
			src.Close()
		}
	}()

	generation, err := p.beginNativeLoad(ctx)
	if err != nil {
		return NativeFormat{}, err
	}
	readCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	stopAbort := context.AfterFunc(readCtx, src.Abort)
	format, err := readALACFormat(src)
	stopAbort()
	readErr := readCtx.Err()
	cancel()
	if readErr != nil {
		return NativeFormat{}, fmt.Errorf("read ALAC format: %w", readErr)
	}
	if err != nil {
		return NativeFormat{}, err
	}
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return NativeFormat{}, fmt.Errorf("rewind ALAC stream: %w", err)
	}
	pcm, err := nativePCM(device, format)
	if err != nil {
		return NativeFormat{}, err
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.mp == nil {
		return NativeFormat{}, errors.New("vlc: player closed")
	}
	if p.loadGen != generation {
		return NativeFormat{}, errors.New("vlc: native-rate load was superseded")
	}
	if err := ctx.Err(); err != nil {
		return NativeFormat{}, err
	}
	inst, mp, watch, err := openPlayer(pcm)
	if err != nil {
		return NativeFormat{}, err
	}
	if err := ctx.Err(); err != nil {
		C.libvlc_media_player_release(mp)
		C.unwatch_native_output(inst, watch)
		C.libvlc_release(inst)
		return NativeFormat{}, err
	}
	p.releaseLocked()
	p.inst, p.mp = inst, mp
	p.native = &nativeOutput{device: device, format: format, watch: watch}
	transferred = true
	return format, p.loadSourceLocked(src)
}

func (p *Player) beginNativeLoad(ctx context.Context) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if p.mp == nil {
		return 0, errors.New("vlc: player closed")
	}
	// Release the old hardware even if the new track's initialization fails.
	p.stopLocked()
	return p.loadGen, nil
}

func (p *Player) useSystemOutputLocked() error {
	if p.mp == nil {
		return errors.New("vlc: player closed")
	}
	if p.native == nil {
		return nil
	}
	inst, mp, _, err := openPlayer("")
	if err != nil {
		return err
	}
	p.releaseLocked()
	p.inst, p.mp = inst, mp
	return nil
}

func (p *Player) loadSourceLocked(src Source) error {
	p.detachLocked()
	cm := newCallbackMedia(src)
	media := cm.newMedia(p.inst)
	if media == nil {
		cm.release()
		return fmt.Errorf("vlc: libvlc_media_new_callbacks failed")
	}
	defer C.libvlc_media_release(media)

	C.libvlc_media_player_set_media(p.mp, media)
	p.cur = cm
	p.lastURL = ""
	if err := p.playLocked(); err != nil {
		p.detachLocked()
		return err
	}
	return nil
}

// detachLocked stops playback and frees the current callback source, if any.
// Abort runs first so a Read blocked on an in-progress download returns and
// libvlc_media_player_stop can join the input thread. The media is detached so
// nothing can re-invoke the open callback on a released source.
func (p *Player) detachLocked() {
	if p.cur == nil {
		return
	}
	p.cur.src.Abort()
	C.libvlc_media_player_stop(p.mp)
	C.libvlc_media_player_set_media(p.mp, nil)
	p.cur.release()
	p.cur = nil
}

func (p *Player) playLocked() error {
	p.loadGen++
	if ret := C.libvlc_media_player_play(p.mp); ret != 0 {
		return fmt.Errorf("vlc: play failed (ret %d)", int(ret))
	}
	// Volume/mute belong to the existing player and the desktop mixer. Repeated
	// reapplication here overwrote external mixer changes on every new track.
	return nil
}

// Volume reports the live mixer state rather than the last slider request.
// Together with not re-applying volume on every Load, this is from PR #1 (https://github.com/Kapy2003/Kapple_Music/pull/1).
func (p *Player) Volume() (int, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.native != nil {
		return 100, false
	}
	if p.mp == nil {
		return p.volume, false
	}
	vol := int(C.libvlc_audio_get_volume(p.mp))
	if vol < 0 {
		vol = p.volume
	}
	return vol, C.libvlc_audio_get_mute(p.mp) == 1
}

// SetTime seeks within the currently loaded media to posMs milliseconds.
// If VLC is already playing the call is synchronous (instant disk-cache seek).
// If VLC is still opening (e.g. right after Load), it polls up to 5 s for the
// playing state before applying — so it is safe to call immediately after Load.
func (p *Player) SetTime(posMs int64) {
	if posMs < 0 {
		return
	}
	p.mu.Lock()
	if p.mp == nil {
		p.mu.Unlock()
		return
	}
	state := C.libvlc_media_player_get_state(p.mp)
	if state == C.libvlc_Playing || state == C.libvlc_Paused {
		C.libvlc_media_player_set_time(p.mp, C.libvlc_time_t(posMs))
		p.mu.Unlock()
		return
	}
	myGen := p.loadGen
	p.mu.Unlock()
	go func() {
		// 10s deadline — throttled CPUs take longer to open the HLS stream
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			time.Sleep(100 * time.Millisecond)
			p.mu.Lock()
			if p.loadGen != myGen {
				p.mu.Unlock()
				return // track changed or player closed — drop seek
			}
			if p.mp == nil {
				p.mu.Unlock()
				return
			}
			state := C.libvlc_media_player_get_state(p.mp)
			if state == C.libvlc_Playing || state == C.libvlc_Paused {
				C.libvlc_media_player_set_time(p.mp, C.libvlc_time_t(posMs))
				p.mu.Unlock()
				return
			}
			p.mu.Unlock()
		}
	}()
}

// Time returns the current position and total length in milliseconds, plus a
// short state string ("playing", "paused", "stopped", "ended", "error").
func (p *Player) Time() (posMs, lengthMs int64, state string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.mp == nil {
		return 0, 0, "stopped"
	}
	posMs = int64(C.libvlc_media_player_get_time(p.mp))
	lengthMs = int64(C.libvlc_media_player_get_length(p.mp))
	state = vlcStateName(C.libvlc_media_player_get_state(p.mp))
	return
}

// CheckNativeOutput stops failed playback and reports the output error. VLC
// can accept Load before the audio output has actually opened.
func (p *Player) CheckNativeOutput() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.native == nil || !C.native_output_failed(p.native.watch) {
		return ""
	}
	if p.cur != nil {
		p.stopLocked()
	}
	return fmt.Sprintf("Direct ALSA output failed on %s at %g kHz. Check that the device is free and supports the track's format.",
		p.native.device, float64(p.native.format.SampleRate)/1000)
}

// SourceEnded reports whether the attached source delivered all of its data and ended cleanly, as opposed to failing or
// being aborted. libvlc reaching its end while this is false means the read failed, not that the track ended.
func (p *Player) SourceEnded() bool {
	p.mu.Lock()
	cm := p.cur
	p.mu.Unlock()
	return cm != nil && cm.eof.Load()
}

// Pause pauses playback.
func (p *Player) Pause() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.mp == nil {
		return
	}
	C.libvlc_media_player_set_pause(p.mp, 1)
}

// Resume resumes playback.
func (p *Player) Resume() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.mp == nil {
		return
	}
	C.libvlc_media_player_set_pause(p.mp, 0)
}

// SetVolume sets the audio volume. vol is 0–200 (100 = 100%).
func (p *Player) SetVolume(vol int) {
	if vol < 0 {
		vol = 0
	}
	if vol > 200 {
		vol = 200
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.native != nil {
		return // only hardware volume can change in native-rate mode
	}
	p.volume = vol
	if p.mp == nil {
		return
	}
	C.libvlc_audio_set_mute(p.mp, 0)
	C.libvlc_audio_set_volume(p.mp, C.int(vol))
}

// Stop halts playback immediately without releasing the player.
// The player remains usable for a subsequent Load call.
func (p *Player) Stop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.mp != nil {
		p.stopLocked()
	}
}

func (p *Player) stopLocked() {
	p.detachLocked()
	C.libvlc_media_player_stop(p.mp)
	p.loadGen++ // cancel delayed seeks even if no new track follows Stop
}

// Close releases all libvlc resources.
func (p *Player) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.releaseLocked()
}

func (p *Player) releaseLocked() {
	p.loadGen++ // background pollers see stale and never touch the released player
	if p.mp != nil {
		p.detachLocked()
		C.libvlc_media_player_stop(p.mp)
		C.libvlc_media_player_release(p.mp)
		p.mp = nil
	}
	if p.inst != nil {
		if p.native != nil {
			C.unwatch_native_output(p.inst, p.native.watch)
			p.native = nil
		}
		C.libvlc_release(p.inst)
		p.inst = nil
	}
}

func vlcStateName(s C.libvlc_state_t) string {
	switch s {
	case C.libvlc_NothingSpecial:
		return "stopped"
	case C.libvlc_Opening:
		return "opening"
	case C.libvlc_Buffering:
		return "buffering"
	case C.libvlc_Playing:
		return "playing"
	case C.libvlc_Paused:
		return "paused"
	case C.libvlc_Stopped:
		return "stopped"
	case C.libvlc_Ended:
		return "ended"
	case C.libvlc_Error:
		return "error"
	default:
		return "unknown"
	}
}
