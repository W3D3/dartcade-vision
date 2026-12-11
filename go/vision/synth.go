package vision

import (
	"image"
	"math"
	"math/rand/v2"
)

// SynthCamera renders a made-up camera's view of the board, for tests and for bootstrapping a
// dataset before real frames exist. It is a cartoon: flat beds, no shadows or glare, and lens
// distortion only when K1 says. Accuracy measured on it says the pipeline's geometry and logic work, nothing about real
// boards.
type SynthCamera struct {
	Board         Homography // board → image
	Width, Height int
	Lean          Point   // the image direction a dart's barrel rises from its tip, unit length
	K1            float64 // radial lens distortion: see Lens
	Rings         Rings   // the board's
	background    *image.Gray
}

// SynthDart is a dart on the board: where its tip is, and how much its lean differs from the
// camera's (radians) so no two darts look alike.
type SynthDart struct {
	Tip  Point
	Turn float64
}

// SynthRig is three cameras round the board, 120° apart, each looking up at it from below its edge,
// at width×height pixels.
func SynthRig(width, height int) []*SynthCamera {
	cams := make([]*SynthCamera, 3)
	s := 0.42 * float64(height) // the double wire's radius in pixels
	for i := range cams {
		phi := float64(i) * 2 * math.Pi / 3
		c, sn := math.Cos(phi), math.Sin(phi)
		rot := Homography{c, -sn, 0, sn, c, 0, 0, 0, 1}
		persp := Homography{s, 0, float64(width) / 2, 0, -0.75 * s, float64(height) / 2, 0, 0.2, 1}
		cams[i] = &SynthCamera{Board: mul(persp, rot), Width: width, Height: height, Lean: Point{0.35, -0.94}, Rings: StandardRings}
	}
	return cams
}

// Render is the camera's frame with darts on the board, its brightness scaled by gain (1: as
// calibrated) and Gaussian sensor noise of sigma noise.
func (c *SynthCamera) Render(darts []SynthDart, gain, noise float64, rng *rand.Rand) *image.Gray {
	if c.background == nil {
		c.background = c.drawBoard()
	}
	img := image.NewGray(c.background.Rect)
	copy(img.Pix, c.background.Pix)
	for _, d := range darts {
		c.drawDart(img, d)
	}
	for i, v := range img.Pix {
		f := float64(v)*gain + rng.NormFloat64()*noise
		img.Pix[i] = uint8(math.Max(0, math.Min(255, math.Round(f))))
	}
	return img
}

// RenderHand is a frame with a hand (a large bright blob) in front of the board, as during a takeout.
func (c *SynthCamera) RenderHand(darts []SynthDart, rng *rand.Rand) *image.Gray {
	img := c.Render(darts, 1, 2, rng)
	cx, cy := float64(c.Width)*0.45, float64(c.Height)*0.5
	rx, ry := float64(c.Width)*0.18, float64(c.Height)*0.3
	for y := 0; y < c.Height; y++ {
		for x := 0; x < c.Width; x++ {
			if dx, dy := (float64(x)-cx)/rx, (float64(y)-cy)/ry; dx*dx+dy*dy <= 1 {
				img.Pix[y*img.Stride+x] = 175
			}
		}
	}
	return img
}

// Project is where the camera sees the board point p.
func (c *SynthCamera) Project(p Point) Point { return c.lens().Distort(c.Board.Apply(p)) }

func (c *SynthCamera) lens() Lens {
	return Lens{K1: c.K1, Centre: Point{float64(c.Width) / 2, float64(c.Height) / 2}, Scale: float64(c.Width) / 2}
}

func (c *SynthCamera) drawBoard() *image.Gray {
	inv, err := c.Board.Inverse()
	if err != nil {
		panic(err) // the rig's homographies are made invertible by construction
	}
	img := image.NewGray(image.Rect(0, 0, c.Width, c.Height))
	for y := 0; y < c.Height; y++ {
		for x := 0; x < c.Width; x++ {
			p := c.lens().Undistort(Point{float64(x) + 0.5, float64(y) + 0.5})
			img.Pix[y*img.Stride+x] = c.Rings.shade(inv.Apply(p))
		}
	}
	return img
}

// shade is the gray of the board at p: dark and cream beds, red and green rings as two grays,
// bright wires, a black number ring and the wall around it.
func (rs Rings) shade(p Point) uint8 {
	r := math.Hypot(p.X, p.Y)
	for _, w := range rs.radii() {
		if math.Abs(r-w) < 0.004 {
			return 190
		}
	}
	switch {
	case r > 1.35:
		return 95
	case r > 1:
		return 25
	case r <= rs.Bull50:
		return 110
	case r <= rs.Bull25:
		return 140
	}
	cw := math.Mod(math.Pi/2-math.Atan2(p.Y, p.X)+2*math.Pi+half, 2*math.Pi)
	even := int(cw/(2*half))%2 == 0
	if m := math.Mod(cw, 2*half); m < 0.004/r || 2*half-m < 0.004/r { // the radial wires
		return 190
	}
	ring := rs.ring(r)
	switch {
	case ring && even:
		return 80
	case ring:
		return 120
	case even:
		return 35
	default:
		return 205
	}
}

// drawDart draws the barrel (narrow, shiny) rising from the tip, the shaft, then the flight (wide).
func (c *SynthCamera) drawDart(img *image.Gray, d SynthDart) {
	tip := c.Project(d.Tip)
	cs, sn := math.Cos(d.Turn), math.Sin(d.Turn)
	dir := Point{c.Lean.X*cs - c.Lean.Y*sn, c.Lean.X*sn + c.Lean.Y*cs}
	unit := float64(c.Height) / 360 // the parts' sizes at 360 px high
	segments := []struct {
		from, to, halfWidth float64
		v                   uint8
	}{
		{0, 34 * unit, 1.2 * unit, 250},
		{34 * unit, 48 * unit, 1.6 * unit, 60},
		{48 * unit, 64 * unit, 5 * unit, 165},
	}
	for _, s := range segments {
		for t := s.from; t <= s.to; t += 0.5 {
			for w := -s.halfWidth; w <= s.halfWidth; w += 0.5 {
				x := int(math.Floor(tip.X + dir.X*t - dir.Y*w))
				y := int(math.Floor(tip.Y + dir.Y*t + dir.X*w))
				if image.Pt(x, y).In(img.Rect) {
					img.Pix[y*img.Stride+x] = s.v
				}
			}
		}
	}
}

// Lens is a camera's radial distortion around Centre: a point r from it (in units of Scale pixels)
// that a pinhole camera would see appears at r·(1 + K1·r²). Cheap wide lenses bend straight lines
// outward at the middle (barrel distortion, K1 < 0).
type Lens struct {
	K1     float64
	Centre Point
	Scale  float64
}

// Distort is where the lens puts a pinhole camera's point p.
func (l Lens) Distort(p Point) Point {
	if l.K1 == 0 {
		return p
	}
	dx, dy := (p.X-l.Centre.X)/l.Scale, (p.Y-l.Centre.Y)/l.Scale
	f := 1 + l.K1*(dx*dx+dy*dy)
	return Point{l.Centre.X + dx*f*l.Scale, l.Centre.Y + dy*f*l.Scale}
}

// Undistort is Distort's inverse, by fixed-point iteration (the distortion is small).
func (l Lens) Undistort(p Point) Point {
	if l.K1 == 0 {
		return p
	}
	dx, dy := (p.X-l.Centre.X)/l.Scale, (p.Y-l.Centre.Y)/l.Scale
	ux, uy := dx, dy
	for range 20 {
		f := 1 + l.K1*(ux*ux+uy*uy)
		ux, uy = dx/f, dy/f
	}
	return Point{l.Centre.X + ux*l.Scale, l.Centre.Y + uy*l.Scale}
}
