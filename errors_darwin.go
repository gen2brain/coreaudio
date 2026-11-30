//go:build darwin

package coreaudio

import (
	"errors"
	"strconv"
)

// OSStatus is an error code returned by CoreAudio.
type OSStatus int32

var statusNames = map[OSStatus]string{
	-4:     "unimplemented",
	-50:    "parameter error",
	-108:   "out of memory",
	-10879: "invalid property",
	-10878: "invalid parameter",
	-10877: "invalid element",
	-10876: "no connection",
	-10875: "failed initialization",
	-10874: "too many frames to process",
	-10868: "format not supported",
	-10867: "uninitialized",
	-10866: "invalid scope",
	-10865: "property not writable",
	-10863: "cannot do in current context",
	-10851: "invalid property value",
	-10850: "property not in use",
	-10849: "initialized",
	-10847: "unauthorized",
	-66745: "render timeout",
}

// Error returns the name or four-character code of the status.
func (s OSStatus) Error() string {
	if n, ok := statusNames[s]; ok {
		return "coreaudio: " + n
	}

	b := []byte{byte(uint32(s) >> 24), byte(uint32(s) >> 16), byte(uint32(s) >> 8), byte(s)}
	for _, c := range b {
		if c < 0x20 || c > 0x7E {
			return "coreaudio: status " + strconv.Itoa(int(s))
		}
	}

	return "coreaudio: '" + string(b) + "'"
}

func check(s int32) error {
	if s == 0 {
		return nil
	}

	return OSStatus(s)
}

// Errors returned for common conditions.
var (
	ErrDeviceInvalidated = errors.New("coreaudio: device invalidated")
	ErrUnsupportedFormat = errors.New("coreaudio: unsupported format")
	ErrNotFound          = errors.New("coreaudio: device not found")
	ErrClosed            = errors.New("coreaudio: closed")
	ErrPartialFrame      = errors.New("coreaudio: partial frame")
	ErrWrongDirection    = errors.New("coreaudio: wrong stream direction")
	ErrNotSupported      = errors.New("coreaudio: not supported")
	ErrPermission        = errors.New("coreaudio: permission denied")
)
