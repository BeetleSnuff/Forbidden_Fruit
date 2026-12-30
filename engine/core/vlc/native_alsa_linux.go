//go:build linux && cgo

package vlc

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

const nativeALSAConfig = `pcm.kapple_native {
    @args [ CARD DEV RATE FORMAT ]
    @args.CARD { type string }
    @args.DEV { type integer }
    @args.RATE { type integer }
    @args.FORMAT { type string }
    type hw
    card $CARD
    device $DEV
    rate $RATE
    channels 2
    format $FORMAT
}
`

// ConfigureNativeALSA adds a constrained hardware PCM to this process's ALSA
// configuration. Call at engine startup before opening any audio outputs.
// The existing ALSA configuration remains in use for normal playback.
func ConfigureNativeALSA() (*os.File, error) {
	base := os.Getenv("ALSA_CONFIG_PATH")
	if base == "" {
		dir := os.Getenv("ALSA_CONFIG_DIR")
		if dir == "" {
			dir = "/usr/share/alsa"
		}
		base = filepath.Join(dir, "alsa.conf")
		if _, err := os.Stat(base); err != nil {
			return nil, fmt.Errorf("locate ALSA configuration: %w", err)
		}
	}
	fd, err := unix.MemfdCreate("kapple-native-alsa", unix.MFD_CLOEXEC)
	if err != nil {
		return nil, fmt.Errorf("create ALSA configuration: %w", err)
	}
	config := os.NewFile(uintptr(fd), "kapple-native-alsa")
	if _, err := config.WriteString(nativeALSAConfig); err != nil {
		config.Close()
		return nil, fmt.Errorf("write ALSA configuration: %w", err)
	}
	if err := os.Setenv("ALSA_CONFIG_PATH", fmt.Sprintf("%s:/proc/%d/fd/%d", base, os.Getpid(), fd)); err != nil {
		config.Close()
		return nil, err
	}
	// Keep the in-memory file open until the playback engine shuts down.
	return config, nil
}

// NativeDevices lists raw ALSA playback endpoints with stable card names.
func NativeDevices() []NativeDevice {
	data, _ := os.ReadFile("/proc/asound/pcm")
	return parseNativeDevices(string(data), func(card int) string {
		id, _ := os.ReadFile(fmt.Sprintf("/proc/asound/card%d/id", card))
		return strings.TrimSpace(string(id))
	})
}

func parseNativeDevices(list string, cardID func(int) string) []NativeDevice {
	devices := []NativeDevice{}
	for _, line := range strings.Split(list, "\n") {
		address, fields, ok := strings.Cut(line, ":")
		if !ok || !strings.Contains(fields, ": playback ") {
			continue
		}
		name, _, _ := strings.Cut(fields, ":")
		cardText, deviceText, _ := strings.Cut(strings.TrimSpace(address), "-")
		card, cardErr := strconv.Atoi(cardText)
		device, deviceErr := strconv.Atoi(deviceText)
		if cardErr != nil || deviceErr != nil || card < 0 || device < 0 {
			continue
		}
		if id := nativeDeviceID(cardID(card), device); id != "" {
			devices = append(devices, NativeDevice{ID: id, Name: strings.TrimSpace(name)})
		}
	}
	return devices
}
