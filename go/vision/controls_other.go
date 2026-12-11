//go:build !linux

package vision

// LockSettings is Linux only for now: ffmpeg can't set exposure or white balance through DirectShow
// or AVFoundation, so the cameras keep their automatics there.
func LockSettings(Device) (func(), string, error) {
	return func() {}, "exposure and white balance stay automatic on this system", nil
}
