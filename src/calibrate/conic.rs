//! The board's outer circle as the camera sees it: an ellipse round the bull, and the view of the
//! board it implies.

use super::plane::{unit, LeastSquares, Pt, H};

/// ax² + bxy + cy² + dx + ey + f = 0.
#[derive(Debug, Clone, Copy)]
pub struct Conic(pub [f64; 6]);

impl Conic {
    fn at(&self, p: Pt) -> f64 {
        let q = &self.0;
        q[0] * p.x * p.x + q[1] * p.x * p.y + q[2] * p.y * p.y + q[3] * p.x + q[4] * p.y + q[5]
    }

    /// Roughly how far p is from the conic, in pixels: its value over its gradient's size.
    fn distance(&self, p: Pt) -> f64 {
        let q = &self.0;
        let (gx, gy) = (2.0 * q[0] * p.x + q[1] * p.y + q[3], q[1] * p.x + 2.0 * q[2] * p.y + q[4]);
        self.at(p).abs() / gx.hypot(gy).max(1e-9)
    }
}

/// The least squares conic through ps with a + c = 1, fitted in coordinates round origin (for
/// conditioning) and returned in the original ones.
fn fit_conic(ps: &[Pt], origin: Pt) -> Result<Conic, String> {
    let mut ls = LeastSquares::new(5);
    for p in ps {
        let (x, y) = (p.x - origin.x, p.y - origin.y);
        ls.add(&[x * x - y * y, x * y, x, y, 1.0, -y * y]);
    }
    let v = ls.solve()?;
    let (a, b, c, d, e, f) = (v[0], v[1], 1.0 - v[0], v[2], v[3], v[4]);
    let (ox, oy) = (origin.x, origin.y);
    Ok(Conic([
        a,
        b,
        c,
        d - 2.0 * a * ox - b * oy,
        e - 2.0 * c * oy - b * ox,
        f + a * ox * ox + b * ox * oy + c * oy * oy - d * ox - e * oy,
    ]))
}

/// SplitMix64: a fixed sequence, so a frame always calibrates the same way.
struct Rng(u64);

impl Rng {
    fn below(&mut self, n: usize) -> usize {
        self.0 = self.0.wrapping_add(0x9e3779b97f4a7c15);
        let mut z = self.0;
        z = (z ^ (z >> 30)).wrapping_mul(0xbf58476d1ce4e5b9);
        z = (z ^ (z >> 27)).wrapping_mul(0x94d049bb133111eb);
        ((z ^ (z >> 31)) % n as u64) as usize
    }
}

/// The ellipses round centre that many of ps lie on (within 2 px), best supported first, each
/// refitted to its points. Several, because a bright rim round the numbers can draw as many rays as
/// the double ring, and an ellipse half on each can be the best supported.
pub fn ellipses(ps: &[Pt], centre: Pt) -> Result<Vec<Conic>, String> {
    if ps.len() < 20 {
        return Err(format!("the board's outer ring found on only {} rays", ps.len()));
    }
    let mut rng = Rng(1);
    let mut all: Vec<Vec<usize>> = Vec::new();
    for _ in 0..2000 {
        let pick: Vec<Pt> = (0..5).map(|_| ps[rng.below(ps.len())]).collect();
        let Ok(q) = fit_conic(&pick, centre) else { continue };
        if q.at(centre) * q.0[0] >= 0.0 {
            continue; // not an ellipse round the bull
        }
        let inliers: Vec<usize> = (0..ps.len()).filter(|&k| q.distance(ps[k]) < 2.0).collect();
        if inliers.len() >= ps.len() / 4 {
            all.push(inliers);
        }
    }
    all.sort_by_key(|f| std::cmp::Reverse(f.len())); // stable
    let mut out = Vec::new();
    let mut kept: Vec<&Vec<usize>> = Vec::new();
    for f in &all {
        if kept.len() == 6 {
            break;
        }
        if kept.iter().any(|k| shared(k, f) > f.len() * 4 / 5) {
            continue; // much the same points as a better one
        }
        let pts: Vec<Pt> = f.iter().map(|&k| ps[k]).collect();
        if let Ok(q) = fit_conic(&pts, centre) {
            kept.push(f);
            out.push(q);
        }
    }
    if out.is_empty() {
        return Err("the board's outer ring is no ellipse".into());
    }
    Ok(out)
}

/// How many of the sorted indices a and b have in common.
fn shared(a: &[usize], b: &[usize]) -> usize {
    b.iter().filter(|k| a.binary_search(k).is_ok()).count()
}

const NO_FIT: &str = "the board's outer ring and the bull don't fit together";

/// The board's view (board units -> pixels, up to a rotation) in which the unit circle is q and the
/// board's centre is c. With H's columns h1, h2, c: H maps the unit circle onto q when h1 and h2 lie
/// on c's polar line (the image of the line at infinity) and are conjugate with equal norms under q,
/// which fixes them up to a rotation.
pub fn view_from_circle(q: &Conic, c: Pt) -> Result<H, String> {
    let q = &q.0;
    let m = [[q[0], q[1] / 2.0, q[3] / 2.0], [q[1] / 2.0, q[2], q[4] / 2.0], [q[3] / 2.0, q[4] / 2.0, q[5]]];
    let cv = [c.x, c.y, 1.0];
    let form = |a: &[f64; 3], b: &[f64; 3]| -> f64 { (0..3).flat_map(|i| (0..3).map(move |j| (i, j))).map(|(i, j)| a[i] * m[i][j] * b[j]).sum() };
    let l: [f64; 3] = std::array::from_fn(|i| (0..3).map(|j| m[i][j] * cv[j]).sum()); // the polar of c
    let u = cross(&l, &[0.0, 0.0, 1.0]);
    let v = cross(&l, &u);
    let kappa = -form(&cv, &cv);
    // q on the polar line, over kappa: must be positive definite
    let (a, b, d) = (form(&u, &u) / kappa, form(&u, &v) / kappa, form(&v, &v) / kappa);
    if a <= 0.0 || a * d - b * b <= 0.0 {
        return Err(NO_FIT.into());
    }
    // The inverse square root of [a b; b d]
    let sq = (a * d - b * b).sqrt();
    let t = (a + d + 2.0 * sq).sqrt();
    let (ra, rb, rd) = ((a + sq) / t, b / t, (d + sq) / t);
    let idet = ra * rd - rb * rb;
    let (ia, ib, id) = (rd / idet, -rb / idet, ra / idet);
    let h1: [f64; 3] = std::array::from_fn(|i| u[i] * ia + v[i] * ib);
    let mut h2: [f64; 3] = std::array::from_fn(|i| u[i] * ib + v[i] * id);
    let make = |h2: &[f64; 3]| [h1[0], h2[0], cv[0], h1[1], h2[1], cv[1], h1[2], h2[2], cv[2]];
    // Not mirrored: the board's +x then +y turn the other way round in the image (its y is down)
    let h = make(&h2);
    let (p1, p2) = (super::plane::apply(&h, Pt::new(1.0, 0.0)), super::plane::apply(&h, Pt::new(0.0, 1.0)));
    if (p1.x - c.x) * (p2.y - c.y) - (p1.y - c.y) * (p2.x - c.x) > 0.0 {
        h2.iter_mut().for_each(|v| *v = -*v);
    }
    Ok(unit(make(&h2)))
}

fn cross(a: &[f64; 3], b: &[f64; 3]) -> [f64; 3] {
    [a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0]]
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::calibrate::plane::apply;

    /// A view of the board, the image of its unit circle as points, and the view recovered from
    /// them up to the board's rotation: every circle round the bull lands where the view puts it.
    #[test]
    fn recovers_a_view_from_its_circle() {
        let view: H = [180.0, 20.0, 640.0, -10.0, -130.0, 360.0, 0.02, 0.18, 1.0];
        let c = apply(&view, Pt::new(0.0, 0.0));
        let ring: Vec<Pt> = (0..90).map(|k| {
            let a = k as f64 * std::f64::consts::PI / 45.0;
            apply(&view, Pt::new(a.cos(), a.sin()))
        }).collect();
        let qs = ellipses(&ring, c).unwrap();
        let got = view_from_circle(&qs[0], c).unwrap();
        for r in [0.3, 0.6, 1.0] {
            // the image of a circle is the same set of points whatever the rotation
            let q = apply(&got, Pt::new(r, 0.0));
            let near = (0..3600).map(|k| {
                let a = k as f64 * std::f64::consts::PI / 1800.0;
                let p = apply(&view, Pt::new(r * a.cos(), r * a.sin()));
                (p.x - q.x).hypot(p.y - q.y)
            }).fold(f64::INFINITY, f64::min);
            assert!(near < 0.5, "radius {r}: {near:.2} px off");
        }
    }
}
