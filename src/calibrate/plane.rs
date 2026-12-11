//! Homographies as nine numbers, row-major: (x, y) -> (h0·x + h1·y + h2, h3·x + h4·y + h5) / (h6·x + h7·y + h8),
//! and fitting them by least squares.

pub type H = [f64; 9];

pub const DEGENERATE: &str = "degenerate points (three in a line, or repeated)";

#[derive(Debug, Clone, Copy, PartialEq, Default)]
pub struct Pt {
    pub x: f64,
    pub y: f64,
}

impl Pt {
    pub fn new(x: f64, y: f64) -> Pt {
        Pt { x, y }
    }
}

pub fn apply(h: &H, p: Pt) -> Pt {
    let w = h[6] * p.x + h[7] * p.y + h[8];
    Pt::new((h[0] * p.x + h[1] * p.y + h[2]) / w, (h[3] * p.x + h[4] * p.y + h[5]) / w)
}

pub fn inverse(h: &H) -> Option<H> {
    let [a, b, c, d, e, f, g, k, l] = *h;
    let mut inv = [e * l - f * k, c * k - b * l, b * f - c * e, f * g - d * l, a * l - c * g, c * d - a * f, d * k - e * g, b * g - a * k, a * e - b * d];
    let det = a * inv[0] + b * inv[3] + c * inv[6];
    if det.abs() < 1e-15 {
        return None;
    }
    inv.iter_mut().for_each(|v| *v /= det);
    Some(inv)
}

pub fn mul(a: &H, b: &H) -> H {
    let mut m = [0.0; 9];
    for r in 0..3 {
        for c in 0..3 {
            m[3 * r + c] = (0..3).map(|k| a[3 * r + k] * b[3 * k + c]).sum();
        }
    }
    m
}

/// h scaled so its last entry is 1.
pub fn unit(mut h: H) -> H {
    let s = h[8];
    h.iter_mut().for_each(|v| *v /= s);
    h
}

/// The least squares homography taking each src point to its dst point (four or more pairs): the
/// direct linear transform with both point sets normalised first (Hartley), which keeps it well
/// conditioned for pixel coordinates. Solving with h8 = 1 is enough: h8 is never near 0 for a
/// camera that sees the board's centre.
pub fn fit_homography(src: &[Pt], dst: &[Pt]) -> Result<H, String> {
    if src.len() != dst.len() || src.len() < 4 {
        return Err("a homography needs four or more point pairs".into());
    }
    let (ns, ts) = normalise(src);
    let (nd, td) = normalise(dst);
    let mut ls = LeastSquares::new(8);
    for (s, d) in ns.iter().zip(&nd) {
        let (x, y, u, v) = (s.x, s.y, d.x, d.y);
        ls.add(&[x, y, 1.0, 0.0, 0.0, 0.0, -u * x, -u * y, u]);
        ls.add(&[0.0, 0.0, 0.0, x, y, 1.0, -v * x, -v * y, v]);
    }
    denormalise(&ls.solve()?, &ts, &td)
}

/// The homography from the normalised frames' solution (h8 = 1) back in the original ones.
pub fn denormalise(sol: &[f64], ts: &H, td: &H) -> Result<H, String> {
    let hn = [sol[0], sol[1], sol[2], sol[3], sol[4], sol[5], sol[6], sol[7], 1.0];
    let td_inv = inverse(td).ok_or(DEGENERATE)?;
    Ok(unit(mul(&td_inv, &mul(&hn, ts))))
}

/// The points with their centroid moved to the origin and their mean distance from it scaled to
/// √2, and the transform that does that.
pub fn normalise(ps: &[Pt]) -> (Vec<Pt>, H) {
    let n = ps.len() as f64;
    let (cx, cy) = (ps.iter().map(|p| p.x).sum::<f64>() / n, ps.iter().map(|p| p.y).sum::<f64>() / n);
    let d: f64 = ps.iter().map(|p| (p.x - cx).hypot(p.y - cy)).sum();
    let s = std::f64::consts::SQRT_2 / (d / n).max(1e-12);
    let t = [s, 0.0, -s * cx, 0.0, s, -s * cy, 0.0, 0.0, 1.0];
    (ps.iter().map(|p| apply(&t, *p)).collect(), t)
}

/// The normal equations (AᵀA | Aᵀb) of a linear least squares problem in n unknowns.
pub struct LeastSquares {
    m: Vec<Vec<f64>>,
}

impl LeastSquares {
    pub fn new(n: usize) -> LeastSquares {
        LeastSquares { m: vec![vec![0.0; n + 1]; n] }
    }

    /// One equation: n coefficients, then its value.
    pub fn add(&mut self, row: &[f64]) {
        for (r, line) in self.m.iter_mut().enumerate() {
            for (c, v) in line.iter_mut().enumerate() {
                *v += row[r] * row[c];
            }
        }
    }

    /// The unknowns, by Gaussian elimination with partial pivoting.
    pub fn solve(&self) -> Result<Vec<f64>, String> {
        let mut m = self.m.clone();
        let n = m.len();
        for col in 0..n {
            let p = (col..n).fold(col, |p, r| if m[r][col].abs() > m[p][col].abs() { r } else { p });
            if m[p][col].abs() < 1e-12 {
                return Err(DEGENERATE.into());
            }
            m.swap(col, p);
            for r in col + 1..n {
                let f = m[r][col] / m[col][col];
                for c in col..=n {
                    m[r][c] -= f * m[col][c];
                }
            }
        }
        let mut x = vec![0.0; n];
        for r in (0..n).rev() {
            let s = m[r][n] - (r + 1..n).map(|c| m[r][c] * x[c]).sum::<f64>();
            x[r] = s / m[r][r];
        }
        Ok(x)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn fits_and_inverts_a_homography() {
        let truth: H = [-160.7, 305.6, 591.7, 158.0, 258.3, 427.9, 0.15, 0.27, 1.0];
        let src: Vec<Pt> = [(0.0, 0.0), (1.0, 0.0), (0.0, 1.0), (-0.7, -0.7), (0.3, -0.9), (-1.0, 0.2)].iter().map(|&(x, y)| Pt::new(x, y)).collect();
        let dst: Vec<Pt> = src.iter().map(|p| apply(&truth, *p)).collect();
        let h = fit_homography(&src, &dst).unwrap();
        let inv = inverse(&h).unwrap();
        for (s, d) in src.iter().zip(&dst) {
            let (q, back) = (apply(&h, *s), apply(&inv, *d));
            assert!((q.x - d.x).hypot(q.y - d.y) < 1e-6 && (back.x - s.x).hypot(back.y - s.y) < 1e-9);
        }
        assert!(fit_homography(&src[..3], &dst[..3]).is_err());
        let line: Vec<Pt> = (0..5).map(|i| Pt::new(i as f64, i as f64)).collect();
        assert!(fit_homography(&line, &dst[..5]).is_err());
    }
}
