package vlc

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"

	"github.com/itouakirai/mp4ff/mp4"
)

func alacInit(t *testing.T, rate uint32, bits, channels byte) []byte {
	t.Helper()
	cookie := make([]byte, 28)
	cookie[9] = bits
	cookie[13] = channels
	binary.BigEndian.PutUint32(cookie[24:], rate)
	config := mp4.CreateUnknownBox("alac", uint64(len(cookie)+8), cookie)
	// The AudioSampleEntry's rate is a 16.16 value. The ALAC cookie has
	// the real rate and precision even if the sample entry says 44.1/16.
	entry := mp4.CreateAudioSampleEntryBox("alac", uint16(channels), 16, 44100, config)
	stsd := mp4.NewStsdBox()
	stsd.AddChild(entry)
	stbl := &mp4.StblBox{}
	stbl.AddChild(stsd)
	minf := &mp4.MinfBox{}
	minf.AddChild(stbl)
	mdia := &mp4.MdiaBox{}
	mdia.AddChild(minf)
	trak := &mp4.TrakBox{}
	trak.AddChild(mdia)
	moov := &mp4.MoovBox{}
	moov.AddChild(trak)
	var init bytes.Buffer
	if err := moov.Encode(&init); err != nil {
		t.Fatal(err)
	}
	return init.Bytes()
}

func TestNativeRateReadsALACFormat(t *testing.T) {
	for _, want := range []NativeFormat{{44100, 16}, {88200, 20}, {96000, 24}, {192000, 24}} {
		got, err := readALACFormat(bytes.NewReader(alacInit(t, uint32(want.SampleRate), byte(want.BitDepth), 2)))
		if err != nil || got != want {
			t.Fatalf("format = %+v, %v; want %+v", got, err, want)
		}
	}
}

func TestNativeRateRejectsUnsupportedOrIncompleteInit(t *testing.T) {
	init := alacInit(t, 44100, 16, 2)
	largeBox := []byte{0x01, 0x00, 0x00, 0x00, 'm', 'o', 'o', 'v'}
	for _, input := range [][]byte{
		alacInit(t, 44100, 24, 6),
		alacInit(t, 44100, 32, 2),
		alacInit(t, 4000, 16, 2),
		init[:len(init)-1],
		largeBox,
	} {
		if got, err := readALACFormat(bytes.NewReader(input)); err == nil {
			t.Fatalf("unsupported initialization accepted as %+v", got)
		}
	}
}

func TestNativePCMConstrainsHardwareRateAndPrecision(t *testing.T) {
	const device = "hw:CARD=USB_DAC,DEV=0"
	got, err := nativePCM(device, NativeFormat{SampleRate: 192000, BitDepth: 24})
	if err != nil || got != "kapple_native:USB_DAC,0,192000,S32_LE" {
		t.Fatalf("24-bit PCM = %q, %v", got, err)
	}
	got, err = nativePCM(device, NativeFormat{SampleRate: 44100, BitDepth: 16})
	if err != nil || !strings.HasSuffix(got, ",44100,UNKNOWN") {
		t.Fatalf("16-bit PCM = %q, %v", got, err)
	}
	for _, id := range []string{"default", "plughw:CARD=USB_DAC,DEV=0", device + ",RATE=48000"} {
		if _, err := nativePCM(id, NativeFormat{SampleRate: 44100, BitDepth: 16}); err == nil {
			t.Errorf("accepted non-hardware device %q", id)
		}
	}
}
