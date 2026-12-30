//go:build !linux || !cgo

package vlc

import "os"

func ConfigureNativeALSA() (*os.File, error) { return nil, nil }
func NativeDevices() []NativeDevice          { return nil }
