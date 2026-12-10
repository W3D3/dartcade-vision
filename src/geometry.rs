//! Image/board coordinate math: lens undistortion and the per-camera homography.
//!
//! Calibrating (fitting the homography and any lens model) happens beforehand. Detection only
//! applies the result: a distorted image pixel is undistorted, then mapped to board coordinates.

/// A point in an image, in pixels of the original (distorted) camera frame.
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct ImagePoint {
    pub x: f64,
    pub y: f64,
}

/// A point on the board in normalised units: bull at the origin, y up,
/// r = 1 at the outer double wire (170 mm).
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct BoardPoint {
    pub x: f64,
    pub y: f64,
}

impl ImagePoint {
    pub fn new(x: f64, y: f64) -> Self {
        Self { x, y }
    }
}

/// Pinhole intrinsics plus OpenCV distortion coefficients `[k1, k2, p1, p2, k3]`.
///
/// The full OpenCV model, so a calibration with any of these coefficients undistorts exactly
/// as `cv::undistortPoints` does.
#[derive(Debug, Clone, Copy)]
pub struct Distortion {
    pub fx: f64,
    pub fy: f64,
    pub cx: f64,
    pub cy: f64,
    pub dist: [f64; 5],
    /// Reprojection intrinsics `P` (new camera matrix). The homography is fit on
    /// points undistorted through this, so undistortion must reproject with it.
    pub new_fx: f64,
    pub new_fy: f64,
    pub new_cx: f64,
    pub new_cy: f64,
}

impl Distortion {
    /// Port of `cv::undistortPoints` with `TermCriteria(COUNT, 5, _)`: five fixed
    /// iterations, radial `k1,k2,k3` and tangential `p1,p2`, reprojected through `P`.
    pub fn undistort(&self, p: ImagePoint) -> ImagePoint {
        let [k1, k2, p1, p2, k3] = self.dist;
        let x0 = (p.x - self.cx) / self.fx;
        let y0 = (p.y - self.cy) / self.fy;
        let (mut x, mut y) = (x0, y0);
        for _ in 0..5 {
            let r2 = x * x + y * y;
            let icdist = 1.0 / (1.0 + ((k3 * r2 + k2) * r2 + k1) * r2);
            let dx = 2.0 * p1 * x * y + p2 * (r2 + 2.0 * x * x);
            let dy = p1 * (r2 + 2.0 * y * y) + 2.0 * p2 * x * y;
            x = (x0 - dx) * icdist;
            y = (y0 - dy) * icdist;
        }
        ImagePoint::new(x * self.new_fx + self.new_cx, y * self.new_fy + self.new_cy)
    }
}

/// The camera's board homography, kept in both directions.
/// `to_image` maps board units to image pixel coordinates.
#[derive(Debug, Clone, Copy)]
pub struct Homography {
    to_image: [[f64; 3]; 3],
    to_board: [[f64; 3]; 3],
}

fn apply(m: &[[f64; 3]; 3], x: f64, y: f64) -> (f64, f64) {
    let w = m[2][0] * x + m[2][1] * y + m[2][2];
    (
        (m[0][0] * x + m[0][1] * y + m[0][2]) / w,
        (m[1][0] * x + m[1][1] * y + m[1][2]) / w,
    )
}

#[allow(clippy::needless_range_loop)] // index math reads as the textbook formula
fn invert(m: &[[f64; 3]; 3]) -> Option<[[f64; 3]; 3]> {
    let c = |r: usize, k: usize| m[(r + 1) % 3][(k + 1) % 3] * m[(r + 2) % 3][(k + 2) % 3]
        - m[(r + 1) % 3][(k + 2) % 3] * m[(r + 2) % 3][(k + 1) % 3];
    let det = m[0][0] * c(0, 0) + m[0][1] * c(0, 1) + m[0][2] * c(0, 2);
    if det.abs() < 1e-12 {
        return None;
    }
    let mut inv = [[0.0; 3]; 3];
    for r in 0..3 {
        for k in 0..3 {
            inv[k][r] = c(r, k) / det; // adjugate is the transposed cofactor matrix
        }
    }
    Some(inv)
}

impl Homography {
    /// From a board -> image matrix. `None` if it is singular.
    pub fn from_board_to_image(m: [[f64; 3]; 3]) -> Option<Self> {
        Some(Self { to_image: m, to_board: invert(&m)? })
    }

    pub fn to_image(&self, p: BoardPoint) -> ImagePoint {
        let (x, y) = apply(&self.to_image, p.x, p.y);
        ImagePoint { x, y }
    }

    pub fn to_board(&self, p: ImagePoint) -> BoardPoint {
        let (x, y) = apply(&self.to_board, p.x, p.y);
        BoardPoint { x, y }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn homography_round_trips() {
        let h = Homography::from_board_to_image([
            [-160.7, 305.6, 591.7],
            [158.0, 258.3, 427.9],
            [0.15, 0.27, 1.0],
        ])
        .unwrap();
        let b = BoardPoint { x: 0.3, y: -0.4 };
        let back = h.to_board(h.to_image(b));
        assert!((back.x - b.x).abs() < 1e-9 && (back.y - b.y).abs() < 1e-9);
    }

    #[test]
    fn zero_distortion_is_a_pinhole_reprojection() {
        // No distortion coefficients: undistort reduces to K^-1 then P.
        let d = Distortion {
            fx: 800.0,
            fy: 800.0,
            cx: 640.0,
            cy: 360.0,
            dist: [0.0; 5],
            new_fx: 800.0,
            new_fy: 800.0,
            new_cx: 640.0,
            new_cy: 360.0,
        };
        let out = d.undistort(ImagePoint::new(700.0, 400.0));
        assert!((out.x - 700.0).abs() < 1e-9 && (out.y - 400.0).abs() < 1e-9);
    }

    /// Forward OpenCV distortion, normalized coords, for the round-trip test.
    fn distort_norm(x: f64, y: f64, [k1, k2, p1, p2, k3]: [f64; 5]) -> (f64, f64) {
        let r2 = x * x + y * y;
        let radial = 1.0 + ((k3 * r2 + k2) * r2 + k1) * r2;
        let xd = x * radial + 2.0 * p1 * x * y + p2 * (r2 + 2.0 * x * x);
        let yd = y * radial + p1 * (r2 + 2.0 * y * y) + 2.0 * p2 * x * y;
        (xd, yd)
    }

    #[test]
    fn undistort_inverts_the_forward_distortion() {
        // undistort(raw) must be the ideal point whose forward distortion is raw.
        let d = Distortion {
            fx: 800.0,
            fy: 800.0,
            cx: 640.0,
            cy: 360.0,
            dist: [0.15, -0.03, 0.001, -0.002, 0.01],
            new_fx: 800.0, // P == K here, so ideal comes back in the same pixel frame
            new_fy: 800.0,
            new_cx: 640.0,
            new_cy: 360.0,
        };
        let raw = ImagePoint::new(1000.0, 500.0);
        let ideal = d.undistort(raw);
        // Re-distort the ideal normalized point and reproject through K.
        let (nx, ny) = ((ideal.x - d.cx) / d.fx, (ideal.y - d.cy) / d.fy);
        let (dx, dy) = distort_norm(nx, ny, d.dist);
        let back = ImagePoint::new(dx * d.fx + d.cx, dy * d.fy + d.cy);
        assert!(
            (back.x - raw.x).abs() < 1e-3 && (back.y - raw.y).abs() < 1e-3,
            "round trip {back:?} != raw {raw:?}"
        );
    }
}
