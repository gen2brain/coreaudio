## coreaudio
[![Status](https://github.com/gen2brain/coreaudio/actions/workflows/test.yml/badge.svg)](https://github.com/gen2brain/coreaudio/actions)
[![Go Reference](https://pkg.go.dev/badge/github.com/gen2brain/coreaudio.svg)](https://pkg.go.dev/github.com/gen2brain/coreaudio)

`coreaudio` provides audio playback, capture, loopback and mixer controls on macOS through
[Core Audio](https://developer.apple.com/documentation/coreaudio), in pure Go. No CGo, no
dependencies.

### Usage

Playback, on the default output device when the UID is empty:

```go
s, err := coreaudio.OpenPlayback("", coreaudio.Config{Rate: 44100, Channels: 2, Format: coreaudio.S16})
defer s.Close()

_, err = s.Write(pcm)
err = s.Drain()
```

Capture from a microphone, or loopback capture of what the system or a few processes play:

```go
s, err := coreaudio.OpenCapture("", coreaudio.Config{Format: coreaudio.F32})
s, err := coreaudio.OpenLoopback(coreaudio.Config{Channels: 2, Format: coreaudio.F32}, pid)

_, err = s.Read(buf)
```

Devices and the mixer:

```go
devs, err := coreaudio.Devices(coreaudio.Render)
events, err := coreaudio.WatchDevices()

m, err := coreaudio.OpenMixer(devs[0].ID, coreaudio.Render)
err = m.SetVolume(0.5)
changes, err := m.Watch()
```

See [cmd](cmd/) and the tests for complete examples.

### Notes

Recording needs the user's permission, without it macOS returns silence:

- A command-line program uses the permission of the terminal it runs in; allow the terminal
  under Microphone (and under System Audio Recording for loopback) in Privacy & Security.
- An app bundle needs `NSMicrophoneUsageDescription` in its Info.plist; `RequestCapturePermission`
  shows the prompt and `CapturePermission` reports the state.

Loopback needs macOS 14.2 or later. Capture must use the device rate; playback converts anything.
