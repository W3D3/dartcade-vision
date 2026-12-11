package vision

import (
	"errors"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// V4L2 controls (linux/videodev2.h, linux/v4l2-controls.h).
const (
	vidiocGCtrl = 0xC008561B // _IOWR('V', 27, struct v4l2_control)
	vidiocSCtrl = 0xC008561C // _IOWR('V', 28, struct v4l2_control)

	cidAutoWhiteBalance = 0x0098090C
	cidPowerLineFreq    = 0x00980918
	cidWhiteBalanceTemp = 0x0098091A
	cidExposureAuto     = 0x009A0901 // 1: manual, 3: aperture priority (auto)
	cidExposureAbsolute = 0x009A0902
	cidExposurePriority = 0x009A0903
)

type v4l2Control struct {
	ID    uint32
	Value int32
}

func ioctlCtrl(fd int, req uintptr, c *v4l2Control) error {
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), req, uintptr(unsafe.Pointer(c))); errno != 0 {
		return errno
	}
	return nil
}

// controlNames are the controls as a person reads them.
var controlNames = map[uint32]string{
	cidExposureAuto:     "exposure",
	cidExposureAbsolute: "exposure value",
	cidExposurePriority: "exposure priority",
	cidAutoWhiteBalance: "white balance",
	cidWhiteBalanceTemp: "white balance value",
	cidPowerLineFreq:    "50 Hz filter",
}

// LockSettings fixes the camera's exposure and white balance at what its automatics chose (call it
// once they have settled), and sets the power-line filter to 50 Hz. It returns a func that puts
// the automatics back, for the next program, and a line saying what was set and
// what this camera doesn't support (many lack some of these controls). The error is only for a
// camera that couldn't be opened.
func LockSettings(dev Device) (restore func(), summary string, err error) {
	if dev.Path == "" {
		return func() {}, "", errors.New("vision: no device node to set controls on")
	}
	fd, err := unix.Open(dev.Path, unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return func() {}, "", err
	}
	get := func(id uint32) (int32, error) {
		c := v4l2Control{ID: id}
		err := ioctlCtrl(fd, vidiocGCtrl, &c)
		return c.Value, err
	}
	var set, unsupported []string
	try := func(id uint32, v int32) {
		if err := ioctlCtrl(fd, vidiocSCtrl, &v4l2Control{ID: id, Value: v}); err != nil {
			unsupported = append(unsupported, controlNames[id])
		} else {
			set = append(set, controlNames[id])
		}
	}
	type saved struct {
		id uint32
		v  int32
	}
	var before []saved
	for _, id := range []uint32{cidExposureAuto, cidAutoWhiteBalance, cidExposurePriority} {
		if v, err := get(id); err == nil {
			before = append(before, saved{id, v})
		}
	}
	// The values the automatics chose, to keep: a camera that can't say keeps its stored value
	exposure, expErr := get(cidExposureAbsolute)
	temp, tempErr := get(cidWhiteBalanceTemp)

	try(cidExposureAuto, 1)
	try(cidExposurePriority, 0) // keep the frame rate: no longer exposures in the dark
	if expErr == nil {
		try(cidExposureAbsolute, exposure)
	} else {
		unsupported = append(unsupported, controlNames[cidExposureAbsolute])
	}
	try(cidAutoWhiteBalance, 0)
	if tempErr == nil {
		try(cidWhiteBalanceTemp, temp)
	} else {
		unsupported = append(unsupported, controlNames[cidWhiteBalanceTemp])
	}
	try(cidPowerLineFreq, 1)
	restore = func() {
		for _, s := range before {
			_ = ioctlCtrl(fd, vidiocSCtrl, &v4l2Control{ID: s.id, Value: s.v})
		}
		unix.Close(fd)
	}
	summary = "set: " + strings.Join(set, ", ")
	if len(set) == 0 {
		summary = "nothing could be set"
	}
	if len(unsupported) > 0 {
		summary += " · not supported: " + strings.Join(unsupported, ", ")
	}
	return restore, summary, nil
}
