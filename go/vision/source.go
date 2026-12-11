package vision

import (
	"context"
	"errors"
	"io"
)

// Source is where a board's events come from, such as its cameras (CameraSource). Run sends event
// batches on out until ctx ends or the source runs dry, and closes out when it returns: it is out's
// only sender.
type Source interface {
	Run(ctx context.Context, out chan<- []Event) error
}

// CameraSource scores darts from camera shots with a Tracker. Each batch ends with MotionChanged
// when the tracker's Motion changed with that shot, starting with the first shot.
type CameraSource struct {
	Shots   Shots
	Tracker *Tracker
}

func (c CameraSource) Run(ctx context.Context, out chan<- []Event) error {
	defer close(out)
	var motion Motion
	for ctx.Err() == nil {
		s, err := c.Shots.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		evs := c.Tracker.Step(s)
		if m := c.Tracker.Motion(); m != motion {
			motion = m
			evs = append(evs, Event{Kind: MotionChanged, At: s.At, Motion: m})
		}
		if len(evs) > 0 {
			select {
			case out <- evs:
			case <-ctx.Done():
			}
		}
	}
	return nil
}
