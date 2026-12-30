//go:build linux && cgo

package vlc

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestNativeDeviceListOnlyIncludesPlayback(t *testing.T) {
	list := "00-00: USB DAC : USB Audio : playback 1 : capture 1\n" +
		"00-01: USB Mic : USB Audio : capture 1\n" +
		"01-03: HDMI : HDMI : playback 1\n" +
		"invalid: Malformed : playback 1\n"
	got := parseNativeDevices(list, func(card int) string {
		return map[int]string{0: "USB", 1: "GPU"}[card]
	})
	want := []NativeDevice{
		{ID: "hw:CARD=USB,DEV=0", Name: "USB DAC"},
		{ID: "hw:CARD=GPU,DEV=3", Name: "HDMI"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("devices = %+v; want %+v", got, want)
	}
}

type observedNativeSource struct {
	*blockingSource
	started chan struct{}
}

func (s observedNativeSource) Read(p []byte) (int, error) {
	close(s.started)
	return s.blockingSource.Read(p)
}

func TestCanceledNativeLoadClosesStreamingSource(t *testing.T) {
	p := newTestPlayer(t)
	defer p.Close()
	src := observedNativeSource{&blockingSource{abort: make(chan struct{})}, make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := p.LoadNativeSource(ctx, src, "hw:CARD=USB,DEV=0")
		done <- err
	}()
	select {
	case <-src.started:
	case <-time.After(2 * time.Second):
		t.Fatal("native load did not start reading the ALAC header")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || !src.closed {
			t.Fatalf("canceled load: err = %v, source closed = %t", err, src.closed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled load did not unblock the ALAC header read")
	}
}

func TestNativeOutputKeepsUnityGain(t *testing.T) {
	p := &Player{native: &nativeOutput{}, volume: 48}
	p.SetVolume(0)
	if volume, muted := p.Volume(); volume != 100 || muted || p.volume != 48 {
		t.Fatalf("native gain changed: live = %d, muted = %t, saved = %d", volume, muted, p.volume)
	}
}
