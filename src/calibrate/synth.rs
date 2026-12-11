//! A made-up camera's view of the empty board, for the calibration tests: flat beds, no shadows or
//! glare, and lens distortion only when k1 says. It shows that the geometry works, nothing about
//! real boards.

use super::plane::{apply, inverse, mul, Pt, H};
use super::{radii, Fit, Gray, HALF};
use crate::scoring::Rings;
use std::f64::consts::PI;

pub struct Camera {
    pub board: H,
    pub width: usize,
    pub height: usize,
    /// Radial lens distortion round the image centre, in half-widths: r -> r·(1 + k1·r²).
    pub k1: f64,
    pub rings: Rings,
}

/// Three cameras round the board, 120° apart, each looking up at it from below its edge.
pub fn rig(width: usize, height: usize) -> Vec<Camera> {
    let s = 0.42 * height as f64; // the double wire's radius in pixels
    (0..3)
        .map(|i| {
            let phi = i as f64 * 2.0 * PI / 3.0;
            let rot = [phi.cos(), -phi.sin(), 0.0, phi.sin(), phi.cos(), 0.0, 0.0, 0.0, 1.0];
            let persp = [s, 0.0, width as f64 / 2.0, 0.0, -0.75 * s, height as f64 / 2.0, 0.0, 0.2, 1.0];
            Camera { board: mul(&persp, &rot), width, height, k1: 0.0, rings: Rings::REGULATION }
        })
        .collect()
}

/// A 1280×720 camera: the double ring s pixels across at its widest, squashed by squash along the
/// camera's view, perspective p (the near side larger), the bull at (cx, cy), the board turned by turn.
pub fn posed(s: f64, squash: f64, p: f64, cx: f64, cy: f64, turn: f64, k1: f64) -> Camera {
    let rot = [turn.cos(), -turn.sin(), 0.0, turn.sin(), turn.cos(), 0.0, 0.0, 0.0, 1.0];
    let persp = [s, 0.0, cx, 0.0, -squash * s, cy, 0.0, p, 1.0];
    Camera { board: mul(&persp, &rot), width: 1280, height: 720, k1, rings: Rings::REGULATION }
}

/// Gaussian noise from a fixed sequence.
pub struct Noise(u64);

impl Noise {
    pub fn new(seed: u64) -> Noise {
        Noise(seed)
    }

    fn uniform(&mut self) -> f64 {
        self.0 ^= self.0 << 13;
        self.0 ^= self.0 >> 7;
        self.0 ^= self.0 << 17;
        (self.0 >> 11) as f64 / (1u64 << 53) as f64
    }

    pub fn normal(&mut self) -> f64 {
        (-2.0 * (1.0 - self.uniform()).ln()).sqrt() * (2.0 * PI * self.uniform()).cos()
    }
}

impl Camera {
    fn lens(&self, p: Pt, inverse: bool) -> Pt {
        if self.k1 == 0.0 {
            return p;
        }
        let (c, scale) = (Pt::new(self.width as f64 / 2.0, self.height as f64 / 2.0), self.width as f64 / 2.0);
        let (dx, dy) = ((p.x - c.x) / scale, (p.y - c.y) / scale);
        let (mut ux, mut uy) = (dx, dy);
        if inverse {
            for _ in 0..20 {
                let f = 1.0 + self.k1 * (ux * ux + uy * uy);
                (ux, uy) = (dx / f, dy / f);
            }
        } else {
            let f = 1.0 + self.k1 * (dx * dx + dy * dy);
            (ux, uy) = (dx * f, dy * f);
        }
        Pt::new(c.x + ux * scale, c.y + uy * scale)
    }

    /// Where the camera sees the board point p.
    pub fn project(&self, p: Pt) -> Pt {
        self.lens(apply(&self.board, p), false)
    }

    /// The frame, its brightness scaled by gain and with Gaussian sensor noise of sigma noise.
    pub fn render(&self, gain: f64, noise: f64, rng: &mut Noise) -> Vec<u8> {
        let inv = inverse(&self.board).expect("the rig's homographies are invertible");
        let mut out = Vec::with_capacity(self.width * self.height);
        for y in 0..self.height {
            for x in 0..self.width {
                let p = self.lens(Pt::new(x as f64 + 0.5, y as f64 + 0.5), true);
                let v = shade(&self.rings, apply(&inv, p)) as f64 * gain + rng.normal() * noise;
                out.push(v.round().clamp(0.0, 255.0) as u8);
            }
        }
        out
    }

    pub fn gray<'a>(&self, pix: &'a [u8]) -> Gray<'a> {
        Gray { width: self.width, height: self.height, pix }
    }

    /// The farthest fit puts the playing area from where this camera sees it, in pixels.
    pub fn error(&self, fit: &Fit) -> f64 {
        let mut worst: f64 = 0.0;
        for i in 1..=10 {
            for k in 0..24 {
                let (r, a) = (i as f64 / 10.0, k as f64 * PI / 12.0);
                let p = Pt::new(r * a.cos(), r * a.sin());
                let (q, want) = (apply(&fit.homography, p), self.project(p));
                worst = worst.max((q.x - want.x).hypot(q.y - want.y));
            }
        }
        worst
    }
}

/// The board's gray at p: dark and cream beds, red and green rings as two grays, bright wires, a
/// black number ring and the wall round it.
fn shade(rings: &Rings, p: Pt) -> u8 {
    let r = p.x.hypot(p.y);
    if radii(rings).iter().any(|w| (r - w).abs() < 0.004) {
        return 190;
    }
    if r > 1.35 {
        return 95;
    }
    if r > 1.0 {
        return 25;
    }
    if r <= rings.bull50 {
        return 110;
    }
    if r <= rings.bull25 {
        return 140;
    }
    let cw = (PI / 2.0 - p.y.atan2(p.x) + 2.0 * PI + HALF) % (2.0 * PI);
    let even = ((cw / (2.0 * HALF)) as usize).is_multiple_of(2);
    let m = cw % (2.0 * HALF);
    if m < 0.004 / r || 2.0 * HALF - m < 0.004 / r {
        return 190; // the radial wires
    }
    let ring = r > rings.treble_inner && r <= rings.treble_outer || r > rings.double_inner;
    match (ring, even) {
        (true, true) => 80,
        (true, false) => 120,
        (false, true) => 35,
        (false, false) => 205,
    }
}
