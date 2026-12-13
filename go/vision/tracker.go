package vision

import (
	"fmt"
	"image"
	"log/slog"
	"math"
	"slices"
	"time"

	"github.com/oklog/ulid/v2"
)

// The kinds of Event.
const (
	VisitOpened     = "visit.opened"
	DartDetected    = "dart.detected"
	TakeoutStarted  = "takeout.started"
	TakeoutFinished = "takeout.finished"
	VisitFlagged    = "visit.flagged"  // something reached into the board mid-visit: see Flag
	MotionChanged   = "motion.changed" // from CameraSource, when Tracker.Motion changes
)

// Event is something that happened on the board, at the shot that showed it.
type Event struct {
	Kind   string
	At     time.Time
	Visit  string        // the visit's ID, a ULID
	Index  int           // DartDetected: the dart's place in the visit; VisitFlagged: the darts scored before it
	Dart   Dart          // DartDetected
	Took   time.Duration // TakeoutFinished: how long the takeout took
	Motion Motion        // MotionChanged: what moves now
	Flag   string        // VisitFlagged: why (FlagHand, FlagMoved)
}

// Tracker turns shots into the board's events: a dart that landed and settled, or bounced out, is
// dart.detected (opening a visit first), a large change while a visit is open is
// takeout.started, and the board looking empty again is takeout.finished.
//
// A hand that reaches in mid-visit starts a takeout too. One the board never comes out of empty
// ends after GiveUpAfter; if the hand took no darts out (Detector.Intrusion), the visit is flagged
// (visit.flagged: a hand, or darts that moved) before takeout.finished. A settled change that both
// bares the board where a dart was and covers it elsewhere is a dart that moved: it is scored as
// usual, and the visit flagged. A flag only tells: it changes no score and no visit.
type Tracker struct {
	det *Detector

	// SettleFor is how long nothing may move before a change counts: a dart in flight, or still
	// wobbling, is not scored. About 0.2 s: three shots at 15 a second, six at 30.
	SettleFor time.Duration
	// MotionShare is the share of the board's pixels changing between two shots above which
	// something moved. On the owner's board a landing dart changed 0.5–0.7 %, light glinting on the
	// flights of darts already in the board at most 0.06 %.
	MotionShare float64
	// TakeoutShare is how much of the board must differ from the last settled board (as the last
	// dart left it) to be a hand pulling darts, and TakeoutFor how long: a dart flying close past a
	// camera fills much of its view too, but only for a frame or two.
	TakeoutShare float64
	TakeoutFor   time.Duration
	// GiveUpAfter ends a takeout that can't end on an empty board: the board still this long and
	// something stays (a bounce-out on the surround, a dart dropped on it, the light changed).
	GiveUpAfter time.Duration
	// LateFor is how long after a change began a camera that doesn't see it yet is waited for.
	LateFor time.Duration
	// OnChange, when set, hears every settled change while the board is in play, with the shots it
	// came between: a scored dart (found), or a change the detector could not score (a dart it
	// missed, a shadow), which a dataset needs just as much. clip is the shots from just before the
	// motion began until it settled (at most ClipShots of them), for studying the impact.
	OnChange func(index int, before, after []*image.Gray, tip Point, seen []Sighting, found bool, clip []Shot)

	empty     []*image.Gray // the board with no darts, taken after the last takeout
	lastDart  []*image.Gray // the board as the last dart left it: the next dart's before
	prev      []*image.Gray
	lastMove  time.Time // the last shot that moved
	settled   bool      // the still period since lastMove has been dealt with
	bigSince  time.Time // since when the board is a takeout's worth away from the last settled one; zero: it isn't
	pre       []Shot    // the last still shots, to start a clip with
	steady    []Shot    // the still shots since the last motion (at most StillShots): what is decided on is their average
	clip      []Shot    // the shots since the motion began
	visit     ulid.ULID
	darts     int
	inTakeout bool
	takeoutAt time.Time
	found     []*image.Gray // the board as the takeout found it
	late      lateCams
}

// lateCams is the cameras that had not seen the last dart when it was scored, and where and when
// it landed: one running behind past LateFor shows that dart as a change of its own a moment later.
type lateCams struct {
	cams []int
	tip  Point
	at   time.Time
}

// LateSameDart is how close (board units, 17 mm) and how soon a dart only late cameras see must be
// to the last one to be that dart. On the owner's Pi a camera ran up to 1.2 s behind.
const (
	LateSameDart    = 0.1
	LateSameDartFor = 3 * time.Second
)

// onlyLate reports whether only cameras that were behind on the last dart see this change, soon
// after it: that dart reaching them, whatever they make of it.
func (l lateCams) onlyLate(cams []int, at time.Time) bool {
	if len(cams) == 0 || at.Sub(l.at) > LateSameDartFor {
		return false
	}
	for _, c := range cams {
		if !slices.Contains(l.cams, c) {
			return false
		}
	}
	return true
}

// sameDart reports whether a dart is the last one, seen only now by cameras that were behind.
func (l lateCams) sameDart(tip Point, seen []Sighting, at time.Time) bool {
	if len(seen) == 0 || at.Sub(l.at) > LateSameDartFor || math.Hypot(tip.X-l.tip.X, tip.Y-l.tip.Y) > LateSameDart {
		return false
	}
	for _, s := range seen {
		if !slices.Contains(l.cams, s.Cam) {
			return false
		}
	}
	return true
}

// NewTracker takes a detector over the board's cameras.
func NewTracker(det *Detector) *Tracker {
	return &Tracker{det: det, SettleFor: 180 * time.Millisecond, MotionShare: 0.002, TakeoutShare: 0.02, TakeoutFor: 270 * time.Millisecond, GiveUpAfter: 4 * time.Second, LateFor: time.Second}
}

// StillShots caps how many still shots are averaged: 0.5 s at 30 shots a second.
const StillShots = 15

// ClipShots caps a clip: 1.5 s at 30 shots a second (a hand in view for longer keeps its start).
const ClipShots = 45

// Step takes the next shot and returns the events it caused, if any.
func (t *Tracker) Step(s Shot) []Event {
	prev := t.prev
	t.prev = s.View
	if prev == nil {
		t.lastMove = s.At
		return nil
	}
	moved := t.det.Changed(prev, s.View)
	if t.lastDart != nil && t.det.Changed(t.lastDart, s.View) > t.TakeoutShare {
		if t.bigSince.IsZero() {
			t.bigSince = s.At
		}
	} else {
		t.bigSince = time.Time{}
	}
	if !t.bigSince.IsZero() && s.At.Sub(t.bigSince) >= t.TakeoutFor && !t.visit.IsZero() && !t.inTakeout {
		t.inTakeout, t.takeoutAt, t.found = true, s.At, t.lastDart
		return []Event{t.event(s, TakeoutStarted)}
	}
	if moved > t.MotionShare {
		if t.settled { // the motion begins: a clip from the last still shots on
			t.clip = append([]Shot(nil), t.pre...)
		}
		t.lastMove, t.settled, t.steady = s.At, false, nil
		t.keep(s)
		return nil
	}
	if t.settled {
		if t.inTakeout && s.At.Sub(t.lastMove) >= t.GiveUpAfter {
			return t.giveUp(s)
		}
		if t.pre = append(t.pre, s); len(t.pre) > 2 {
			t.pre = t.pre[len(t.pre)-2:]
		}
		return nil
	}
	t.keep(s)
	if t.steady = append(t.steady, s); len(t.steady) > StillShots {
		t.steady = t.steady[1:]
	}
	if s.At.Sub(t.lastMove) < t.SettleFor {
		return nil
	}
	// Decide on the average of the still shots, not one frame: sensor noise and glints average out
	s = Shot{At: s.At, View: Average(t.steady)}
	// Every camera must see the change before it counts: one running behind shows it later (on
	// the owner's Pi up to 0.6 s), and two cameras alone let one wrong view decide. Up to LateFor
	// after the motion began; then the cameras that see it decide.
	if t.empty != nil && !t.inTakeout && t.bigSince.IsZero() && s.At.Sub(t.clip[0].At) < t.LateFor && t.det.Unseen(t.lastDart, s.View) > 0 {
		return nil
	}
	t.settled = true
	clip := t.clip
	t.clip, t.pre = nil, []Shot{t.steady[len(t.steady)-1]} // a raw frame: clips show what the cameras saw
	// Settled: once per still period
	if t.empty == nil {
		t.empty, t.lastDart = s.View, s.View
		return nil
	}
	if t.inTakeout {
		if !t.det.Empty(t.empty, s.View) {
			return nil // a dart is still in the board (or GiveUpAfter ends it)
		}
		return t.finishTakeout(s)
	}
	if !t.bigSince.IsZero() { // a takeout's worth away from the last settled board, and still
		if t.visit.IsZero() {
			// Nothing in play: whoever stood in view when the reference was taken has gone, or the
			// light changed. The board as it is now is the empty board.
			t.empty, t.lastDart, t.bigSince = s.View, s.View, time.Time{}
		}
		return nil // in a visit: a hand resting in view, not a dart (a takeout once it lasts)
	}
	out, in := t.det.Parts(t.lastDart, s.View, t.empty)
	shifted := !t.visit.IsZero() && out && in       // a dart in the board moved
	if t.det.Removed(t.lastDart, s.View, t.empty) { // a dart pulled out: the takeout has begun (Intrusion judges a move that looks like one)
		t.found, t.lastDart = t.lastDart, s.View
		if t.visit.IsZero() {
			return nil
		}
		t.inTakeout, t.takeoutAt = true, s.At
		return []Event{t.event(s, TakeoutStarted)}
	}
	before := t.lastDart
	tip, seen, found := t.det.Locate(before, s.View, t.empty)
	t.lastDart = s.View // a missed dart is in the board too: the next dart is the change after it
	ok := found == Landed
	if ok && t.late.sameDart(tip, seen, s.At) {
		slog.Info("late camera: the last dart, not a new one", "cams", len(seen))
		ok, found = false, Nothing
	} else if found == Bounced && t.late.onlyLate(t.det.Seeing(before, s.View), s.At) {
		slog.Info("late camera: the last dart, not a bounce-out")
		found = Nothing
	} else if ok {
		t.late = lateCams{tip: tip, at: s.At}
		for cam := range s.View {
			if !slices.ContainsFunc(seen, func(x Sighting) bool { return x.Cam == cam }) {
				t.late.cams = append(t.late.cams, cam)
			}
		}
	}
	if t.OnChange != nil {
		t.OnChange(t.darts, before, s.View, tip, seen, ok, clip)
	}
	var evs []Event
	if shifted {
		evs = append(evs, t.flag(s, FlagMoved))
	}
	if !ok && found != Bounced {
		return evs
	}
	if t.visit.IsZero() {
		t.visit = ulid.Make()
		evs = append(evs, t.event(s, VisitOpened))
	}
	e := t.event(s, DartDetected)
	e.Index, e.Dart = t.darts, t.det.Rings.DartAt(tip)
	if found == Bounced {
		e.Dart = BounceOut
	}
	evs = append(evs, e)
	t.darts++
	return evs
}

// giveUp ends a takeout the board never came out of empty. If the hand has gone and took no darts
// out (Detector.Intrusion), it was no takeout: the visit is flagged first. Judged only now, not when
// the hand first leaves: a takeout half done (some darts out, the rest still in) looks like darts
// that moved.
func (t *Tracker) giveUp(s Shot) []Event {
	var evs []Event
	if t.bigSince.IsZero() {
		if why := t.det.Intrusion(t.found, s.View, t.empty); why != "" {
			evs = append(evs, t.flag(s, why))
		}
	}
	return append(evs, t.finishTakeout(s)...)
}

// finishTakeout ends the takeout: the board as it is now is the empty board (the light may have
// changed since, or something stayed behind: a bounce-out on the surround).
func (t *Tracker) finishTakeout(s Shot) []Event {
	e := t.event(s, TakeoutFinished)
	e.Took = s.At.Sub(t.takeoutAt)
	evs := []Event{e}
	t.empty, t.lastDart = s.View, s.View
	t.visit, t.darts, t.inTakeout, t.bigSince = ulid.ULID{}, 0, false, time.Time{}
	return evs
}

// Average is each camera's mean frame over shots.
func Average(shots []Shot) []*image.Gray {
	if len(shots) == 1 {
		return shots[0].View
	}
	out := make([]*image.Gray, len(shots[0].View))
	for cam := range out {
		first := shots[0].View[cam]
		sum := make([]uint32, len(first.Pix))
		for _, sh := range shots {
			for i, v := range sh.View[cam].Pix {
				sum[i] += uint32(v)
			}
		}
		g := image.NewGray(first.Rect)
		n := uint32(len(shots))
		for i, v := range sum {
			g.Pix[i] = uint8((v + n/2) / n)
		}
		out[cam] = g
	}
	return out
}

// keep adds s to the clip, up to ClipShots.
func (t *Tracker) keep(s Shot) {
	if len(t.clip) < ClipShots {
		t.clip = append(t.clip, s)
	}
}

// Missed counts a dart the tracker didn't see (a person says one landed) into the visit: now is
// the board with it, and becomes the next dart's before. It returns the board before it and the
// dart's place in the visit, and visit.opened if this opened the visit; false while the board
// isn't in play (no empty board yet, or a takeout).
func (t *Tracker) Missed(s Shot) (before []*image.Gray, index int, evs []Event, ok bool) {
	if t.lastDart == nil || t.inTakeout {
		return nil, 0, nil, false
	}
	if t.visit.IsZero() {
		t.visit = ulid.Make()
		evs = append(evs, t.event(s, VisitOpened))
	}
	before, index = t.lastDart, t.darts
	t.lastDart = s.View
	t.darts++
	return before, index, evs, true
}

// Reset forgets the board: the next still shot is the empty board again.
func (t *Tracker) Reset() {
	*t = Tracker{det: t.det, SettleFor: t.SettleFor, MotionShare: t.MotionShare, TakeoutShare: t.TakeoutShare, TakeoutFor: t.TakeoutFor, GiveUpAfter: t.GiveUpAfter, LateFor: t.LateFor, OnChange: t.OnChange}
}

// Phase is what the tracker is waiting for: its kind (waiting, takeout, ready, visit) and a line for
// people.
func (t *Tracker) Phase() (kind, text string) {
	switch {
	case t.empty == nil:
		return "waiting", "waiting for a still, empty board"
	case t.inTakeout:
		return "takeout", "takeout: waiting for the empty board"
	case t.visit.IsZero():
		return "ready", "ready: throw"
	default:
		return "visit", fmt.Sprintf("visit: %d darts", t.darts)
	}
}

// Motion is what moves on the board as the tracker's frame differencing sees it.
type Motion string

const (
	MotionTakeout Motion = "takeout" // a takeout is under way
	MotionHand    Motion = "hand"    // a takeout's worth of the board differs from the last settled board, not yet for TakeoutFor
	MotionWaiting Motion = "waiting" // no still, empty board yet
	MotionDart    Motion = "dart"    // something smaller moved, and the board hasn't settled since
	MotionStable  Motion = "stable"  // nothing moved since the board last settled
)

// Motion is what moves now, the first that holds in the order of the constants.
func (t *Tracker) Motion() Motion {
	switch {
	case t.inTakeout:
		return MotionTakeout
	case !t.bigSince.IsZero():
		return MotionHand
	case t.empty == nil:
		return MotionWaiting
	case !t.settled:
		return MotionDart
	}
	return MotionStable
}

func (t *Tracker) flag(s Shot, why string) Event {
	slog.Warn("visit flagged", "why", why, "darts", t.darts)
	e := t.event(s, VisitFlagged)
	e.Index, e.Flag = t.darts, why
	return e
}

func (t *Tracker) event(s Shot, kind string) Event {
	return Event{Kind: kind, At: s.At, Visit: t.visit.String()}
}
