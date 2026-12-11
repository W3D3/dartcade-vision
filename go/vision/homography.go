package vision

import (
	"errors"
	"math"
)

// Homography maps one plane onto another: (x, y) → (h0·x + h1·y + h2, h3·x + h4·y + h5) / (h6·x + h7·y + h8).
// A camera's calibration is the homography from the board plane (board units) to its image (pixels).
type Homography [9]float64

var errDegenerate = errors.New("vision: degenerate points (three in a line, or repeated)")

// Apply maps p through h.
func (h Homography) Apply(p Point) Point {
	w := h[6]*p.X + h[7]*p.Y + h[8]
	return Point{(h[0]*p.X + h[1]*p.Y + h[2]) / w, (h[3]*p.X + h[4]*p.Y + h[5]) / w}
}

// Inverse is the homography mapping back.
func (h Homography) Inverse() (Homography, error) {
	a, b, c, d, e, f, g, k, l := h[0], h[1], h[2], h[3], h[4], h[5], h[6], h[7], h[8]
	inv := Homography{e*l - f*k, c*k - b*l, b*f - c*e, f*g - d*l, a*l - c*g, c*d - a*f, d*k - e*g, b*g - a*k, a*e - b*d}
	det := a*inv[0] + b*inv[3] + c*inv[6]
	if math.Abs(det) < 1e-15 {
		return Homography{}, errDegenerate
	}
	for i := range inv {
		inv[i] /= det
	}
	return inv, nil
}

// mul is the homography a·b: b applied first.
func mul(a, b Homography) Homography {
	var m Homography
	for r := 0; r < 3; r++ {
		for c := 0; c < 3; c++ {
			for k := 0; k < 3; k++ {
				m[3*r+c] += a[3*r+k] * b[3*k+c]
			}
		}
	}
	return m
}

