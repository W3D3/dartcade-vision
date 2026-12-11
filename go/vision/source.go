package vision

import (
	"context"
	"errors"
	"io"

	"dartcade/bridge/internal/differ"
)

// Source is where a board's events come from, such as its cameras (CameraSource). Run sends event batches on out
// until ctx ends or the source runs dry, and closes out when it returns: it is out's only sender.
type Source interface {
	Run(ctx context.Context, out chan<- []differ.Event) error
}

// CameraSource scores darts from camera shots with a Tracker.
type CameraSource struct {
	Shots   Shots
	Tracker *Tracker
}

func (c CameraSource) Run(ctx context.Context, out chan<- []differ.Event) error {
	defer close(out)
	for ctx.Err() == nil {
		s, err := c.Shots.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if evs := c.Tracker.Step(s); len(evs) > 0 {
			select {
			case out <- evs:
			case <-ctx.Done():
			}
		}
	}
	return nil
}
