//! Calibration: each camera's homography (board -> image) from its view of the empty board, and
//! the board's own ring sizes.
//!
//! - `auto_calibrate` finds the board from one click on the 20's bed.
//! - `from_previous` finds it with no click, the 20 where an earlier calibration of the camera had it.
//! - `from_clicks` fits the five points of `click_points` clicked by hand.
//! - `refine` fits a homography already within a few pixels to the board's own edges.
//! - `fit_rings` measures the board's ring wires from every camera and fits each camera to them.
//!
//! Plain Rust with no OpenCV: it runs once at setup, so its speed doesn't matter.

mod auto;
mod conic;
mod plane;
mod refine;
#[cfg(test)]
mod synth;

pub use auto::{auto_calibrate, from_previous};
pub use refine::{fit_rings, refine};

use crate::geometry::{BoardPoint, ImagePoint};
use crate::scoring::Rings;
use plane::{apply, inverse, Pt, H};

/// A board unit in millimetres: the outer double wire of a regulation board is 170 mm out.
pub const MM_PER_UNIT: f64 = 170.0;

/// An 8-bit gray frame, rows top to bottom.
#[derive(Clone, Copy)]
pub struct Gray<'a> {
    pub width: usize,
    pub height: usize,
    pub pix: &'a [u8],
}

impl Gray<'_> {
    /// The brightness at q by bilinear interpolation, pixel centres at +0.5; `None` outside.
    fn sample(&self, q: Pt) -> Option<f64> {
        let (x, y) = (q.x - 0.5, q.y - 0.5);
        let (x0, y0) = (x.floor(), y.floor());
        // written so a NaN point is outside too
        if !(x0 >= 0.0 && y0 >= 0.0 && x0 + 1.0 < self.width as f64 && y0 + 1.0 < self.height as f64) {
            return None;
        }
        let (fx, fy) = (x - x0, y - y0);
        let (x0, y0) = (x0 as usize, y0 as usize);
        let at = |xx: usize, yy: usize| self.pix[yy * self.width + xx] as f64;
        let top = at(x0, y0) * (1.0 - fx) + at(x0 + 1, y0) * fx;
        let bot = at(x0, y0 + 1) * (1.0 - fx) + at(x0 + 1, y0 + 1) * fx;
        Some(top * (1.0 - fy) + bot * fy)
    }
}

/// A camera's calibration: the homography, board -> image, row-major as dartcade stores it, and
/// how well it fits what it was fitted to.
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct Fit {
    pub homography: [f64; 9],
    /// The board edges it rests on (0 for one fitted to clicks).
    pub points: usize,
    /// Root mean square distance of those edges, or the clicks, from the fit.
    pub error_px: f64,
    /// `error_px` at the board's scale round the bull, or the clicks' error on the board.
    pub error_mm: f64,
}

impl Fit {
    fn of_edges(h: H, points: usize, error_px: f64) -> Fit {
        Fit { homography: h, points, error_px, error_mm: error_px / px_per_mm(&h) }
    }
}

/// How many pixels a millimetre on the board is round the bull, as h shows it.
fn px_per_mm(h: &H) -> f64 {
    let (o, x, y) = (apply(h, Pt::new(0.0, 0.0)), apply(h, Pt::new(0.1, 0.0)), apply(h, Pt::new(0.0, 0.1)));
    ((x.x - o.x).hypot(x.y - o.y) + (y.x - o.x).hypot(y.y - o.y)) / 2.0 / (0.1 * MM_PER_UNIT)
}

/// What a person clicks on each camera's view: where the outer double wire crosses the wires at
/// 20|1, 6|10, 3|19 and 11|14 (about 90° apart, which fix the homography), then the bull's centre
/// (one point more than needed, so the fit has an error to report).
pub fn click_points() -> [BoardPoint; 5] {
    let at = |i: f64| {
        let a = std::f64::consts::FRAC_PI_2 - i * 2.0 * HALF - HALF;
        BoardPoint { x: a.cos(), y: a.sin() }
    };
    [at(0.0), at(5.0), at(10.0), at(15.0), BoardPoint { x: 0.0, y: 0.0 }]
}

/// The calibration fitted to clicks on `click_points`, in that order.
pub fn from_clicks(clicks: &[ImagePoint]) -> Result<Fit, String> {
    let targets: Vec<Pt> = click_points().iter().map(|p| Pt::new(p.x, p.y)).collect();
    if clicks.len() != targets.len() {
        return Err(format!("{} clicks, want {}", clicks.len(), targets.len()));
    }
    let clicks: Vec<Pt> = clicks.iter().map(|c| Pt::new(c.x, c.y)).collect();
    let h = plane::fit_homography(&targets, &clicks)?;
    let inv = inverse(&h).ok_or(plane::DEGENERATE)?;
    let (mut px, mut mm) = (0.0, 0.0);
    for (c, t) in clicks.iter().zip(&targets) {
        let (p, q) = (apply(&inv, *c), apply(&h, *t));
        mm += (p.x - t.x).powi(2) + (p.y - t.y).powi(2);
        px += (q.x - c.x).powi(2) + (q.y - c.y).powi(2);
    }
    let n = clicks.len() as f64;
    Ok(Fit { homography: h, points: 0, error_px: (px / n).sqrt(), error_mm: (mm / n).sqrt() * MM_PER_UNIT })
}

/// Half a segment's angle.
const HALF: f64 = std::f64::consts::PI / 20.0;

/// Every wire circle, innermost first, the outer double wire (1) last.
fn radii(r: &Rings) -> [f64; 6] {
    [r.bull50, r.bull25, r.treble_inner, r.treble_outer, r.double_inner, 1.0]
}

/// A part of the board in one colour: the bulls, outside, or a single bed or treble/double ring
/// segment by the parity of its place round the board (colours alternate). An index into a table.
fn region_at(r: &Rings, p: Pt) -> usize {
    let d = p.x.hypot(p.y);
    if d <= r.bull50 {
        return 0;
    }
    if d <= r.bull25 {
        return 1;
    }
    if d > 1.0 {
        return 2;
    }
    let cw = (std::f64::consts::FRAC_PI_2 - p.y.atan2(p.x) + 2.0 * std::f64::consts::PI + HALF) % (2.0 * std::f64::consts::PI);
    let parity = (cw / (2.0 * HALF)) as usize % 2;
    let ring = d > r.treble_inner && d <= r.treble_outer || d > r.double_inner;
    3 + 2 * ring as usize + parity
}

const REGIONS: usize = 7;

fn median(v: &[f64]) -> f64 {
    if v.is_empty() {
        return f64::NAN;
    }
    let mut s = v.to_vec();
    s.sort_by(f64::total_cmp);
    let n = s.len();
    if n % 2 == 1 {
        s[n / 2]
    } else {
        (s[n / 2 - 1] + s[n / 2]) / 2.0
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn clicks_on_the_true_points_fit_exactly() {
        let truth: H = [-160.7, 305.6, 591.7, 158.0, 258.3, 427.9, 0.15, 0.27, 1.0];
        let clicks: Vec<ImagePoint> = click_points()
            .iter()
            .map(|b| {
                let q = apply(&truth, Pt::new(b.x, b.y));
                ImagePoint::new(q.x, q.y)
            })
            .collect();
        let fit = from_clicks(&clicks).unwrap();
        assert!(fit.error_px < 1e-6 && fit.error_mm < 1e-6, "{fit:?}");
        for (a, b) in fit.homography.iter().zip(truth) {
            assert!((a - b).abs() < 1e-6 * b.abs().max(1.0), "{:?}", fit.homography);
        }
        assert!(from_clicks(&clicks[..4]).is_err());
    }

    #[test]
    fn regions_alternate_round_the_board() {
        let r = Rings::REGULATION;
        let at = |rad: f64, deg: f64| region_at(&r, Pt::new(rad * deg.to_radians().cos(), rad * deg.to_radians().sin()));
        assert_eq!(at(0.4, 90.0), at(0.4, 90.0 - 36.0)); // the 20 and the 18
        assert_ne!(at(0.4, 90.0), at(0.4, 90.0 - 18.0)); // the 20 and the 1
        assert_ne!(at(0.4, 90.0), at(0.6, 90.0)); // single and treble
        assert_eq!(at(0.6, 90.0), at(0.97, 90.0)); // treble and double
        assert_eq!((at(0.01, 0.0), at(0.05, 0.0), at(1.1, 0.0)), (0, 1, 2));
    }
}
