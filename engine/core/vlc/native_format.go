package vlc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"

	"github.com/itouakirai/mp4ff/bits"
	"github.com/itouakirai/mp4ff/mp4"
)

const maxALACInitBytes = 1 << 20

type NativeFormat struct {
	SampleRate int `json:"sampleRate"`
	BitDepth   int `json:"bitDepth"`
}

type NativeDevice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

var hardwareDevice = regexp.MustCompile(`^hw:CARD=([A-Za-z0-9_-]{1,31}),DEV=([0-9]{1,3})$`)

// nativeDeviceID keeps the ALSA arguments in the application's fixed PCM
// definition. User preferences cannot select an ALSA plugin or a config path.
func nativeDeviceID(card string, device int) string {
	id := fmt.Sprintf("hw:CARD=%s,DEV=%d", card, device)
	if !hardwareDevice.MatchString(id) {
		return ""
	}
	return id
}

func nativePCM(device string, format NativeFormat) (string, error) {
	parts := hardwareDevice.FindStringSubmatch(device)
	if parts == nil {
		return "", errors.New("select a direct ALSA hardware device")
	}
	// VLC 3's ALSA output supports S16 and S32 but cannot negotiate packed
	// 24-bit PCM. Keep 24-bit (or 20-bit) samples in a 32-bit container.
	sampleFormat := "S32_LE"
	if format.BitDepth == 16 {
		// S16, S32 and Float32 all represent a 16-bit integer sample exactly.
		// Let VLC pick among them so 16-bit tracks work on 32-bit-only DACs.
		sampleFormat = "UNKNOWN"
	}
	return "kapple_native:" + parts[1] + "," + parts[2] + "," +
		strconv.Itoa(format.SampleRate) + "," + sampleFormat, nil
}

// readALACFormat reads the playback stream's ALACSpecificConfig. Catalog
// quality describes the available versions, not necessarily the stream VLC
// is about to play. The sample-entry rate also cannot represent 96/192 kHz.
func readALACFormat(r io.Reader) (NativeFormat, error) {
	init := &io.LimitedReader{R: r, N: maxALACInitBytes}
	var offset uint64
	for {
		header, err := mp4.DecodeHeader(init)
		if err != nil {
			return NativeFormat{}, fmt.Errorf("read ALAC initialization: %w", err)
		}
		size := header.Size - uint64(header.Hdrlen)
		if size > uint64(init.N) || header.Name == "mdat" || header.Name == "moof" {
			return NativeFormat{}, errors.New("ALAC initialization is missing or too large")
		}
		if header.Name == "moov" {
			body := make([]byte, int(size))
			if _, err := io.ReadFull(init, body); err != nil {
				return NativeFormat{}, fmt.Errorf("read ALAC movie metadata: %w", err)
			}
			box, err := mp4.DecodeMoovSR(header, offset, bits.NewFixedSliceReader(body))
			if err != nil {
				return NativeFormat{}, fmt.Errorf("read ALAC movie metadata: %w", err)
			}
			return alacFormatFromMovie(box.(*mp4.MoovBox))
		}
		if _, err := io.CopyN(io.Discard, init, int64(size)); err != nil {
			return NativeFormat{}, fmt.Errorf("read ALAC initialization: %w", err)
		}
		offset += header.Size
	}
}

func alacFormatFromMovie(moov *mp4.MoovBox) (NativeFormat, error) {
	for _, track := range moov.Traks {
		if track.Mdia == nil || track.Mdia.Minf == nil || track.Mdia.Minf.Stbl == nil {
			continue
		}
		description := track.Mdia.Minf.Stbl.Stsd
		if description == nil || len(description.Children) != 1 {
			continue
		}
		sampleEntry, ok := description.Children[0].(*mp4.UnknownBox)
		if !ok || sampleEntry.Type() != "alac" {
			continue
		}
		box, err := mp4.DecodeAudioSampleEntry(mp4.BoxHeader{
			Name: "alac", Size: uint64(len(sampleEntry.Payload()) + 8), Hdrlen: 8,
		}, 0, bytes.NewReader(sampleEntry.Payload()))
		if err != nil {
			return NativeFormat{}, fmt.Errorf("read ALAC sample entry: %w", err)
		}
		entry := box.(*mp4.AudioSampleEntryBox)
		for _, child := range entry.Children {
			if cookie, ok := child.(*mp4.UnknownBox); ok && cookie.Type() == "alac" {
				return alacCookieFormat(cookie.Payload())
			}
		}
	}
	return NativeFormat{}, errors.New("ALAC track has no decoder configuration")
}

func alacCookieFormat(payload []byte) (NativeFormat, error) {
	// A 4-byte FullBox header followed by the 24-byte ALACSpecificConfig.
	if len(payload) < 28 {
		return NativeFormat{}, errors.New("truncated ALAC decoder configuration")
	}
	config := payload[4:]
	rate := binary.BigEndian.Uint32(config[20:24])
	depth := int(config[5])
	if config[9] != 2 || rate < 8000 || rate > 384000 || (depth != 16 && depth != 20 && depth != 24) {
		return NativeFormat{}, errors.New("native-rate output requires stereo 16-, 20-, or 24-bit ALAC")
	}
	return NativeFormat{SampleRate: int(rate), BitDepth: depth}, nil
}
