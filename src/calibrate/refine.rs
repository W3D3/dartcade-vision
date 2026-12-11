//! Fitting a calibration to the board's own edges, and measuring the board's rings.

use super::plane::{apply, denormalise, normalise, LeastSquares, Pt, H};
use super::{median, radii, region_at, Fit, Gray, MM_PER_UNIT, REGIONS};
use crate::scoring::Rings;

/// h (a camera's calibration, already within a few pixels) fitted to the board's own edges in img,
/// the empty board. Each edge point is projected, the nearest brightness change across it whose two
/// sides go the way the board's regions through h say is taken as where it really is, and h is
/// refitted to those hundreds of points, dropping outliers.
pub fn refine(img: Gray, h: &[f64; 9], rings: &Rings) -> Result<Fit, String> {
    let mut fit = Fit::of_edges(*h, 0, 0.0);
    for iter in 0..6 {
        let window = if iter < 3 { 8.0 } else { 4.0 }; // the first fits may start a few pixels off
        fit = refine_once(img, &fit.homography, rings, window)?.0;
    }
    Ok(fit)
}

/// One round of `refine`: the edges found within window pixels of where h puts them, and h fitted
/// to them with the farthest left out. Also every edge found.
fn refine_once(img: Gray, h: &H, rings: &Rings, window: f64) -> Result<(Fit, Vec<EdgeHit>), String> {
    let found = find_edges(img, h, rings, window);
    if found.len() < 60 {
        return Err(format!("only {} of the board's edges found", found.len()));
    }
    let first = fit_to_edges(&found)?;
    let res: Vec<f64> = found.iter().map(|e| e.off(&first)).collect();
    let cut = 2.5 * median(&res).max(0.3);
    let kept: Vec<EdgeHit> = found.iter().zip(&res).filter(|(_, r)| **r <= cut).map(|(e, _)| *e).collect();
    let fit = fit_to_edges(&kept)?;
    let sum: f64 = kept.iter().map(|e| e.off(&fit).powi(2)).sum();
    Ok((Fit::of_edges(fit, kept.len(), (sum / kept.len() as f64).sqrt()), found))
}

/// The board's ring wires measured from every camera's view of the empty board, and each camera
/// fitted to them. It alternates: refit every camera to the rings so far, then take each wire
/// circle's radius as the median of where all the cameras found it, rescaled so the outer double
/// wire stays 1; until the rings move less than 0.05 mm, then `refine` each camera to them. The inner
/// bull's wire is too small to find and keeps its size. The cameras must already be calibrated to
/// within a few pixels.
pub fn fit_rings(imgs: &[Gray], homs: &[[f64; 9]], mut rings: Rings) -> Result<(Rings, Vec<Fit>), String> {
    let mut homs = homs.to_vec();
    for round in 0..20 {
        let window = if round < 2 { 8.0 } else { 4.0 }; // the regulation rings may lie a few pixels off this board's
        let rounds = each_camera(imgs, &homs, |img, h| refine_once(img, h, &rings, window));
        let mut found: [Vec<f64>; 6] = Default::default();
        for (i, r) in rounds.into_iter().enumerate() {
            let (fit, hits) = r.map_err(|e| format!("camera {i}: {e}"))?;
            homs[i] = fit.homography;
            for e in hits.iter().filter(|e| e.edge.ring >= 0) {
                // shift is from where the camera's previous fit put the edge
                found[e.edge.ring as usize].push(e.edge.at.x.hypot(e.edge.at.y) + e.shift);
            }
        }
        if let Some((i, rs)) = found.iter().enumerate().skip(1).find(|(_, rs)| rs.len() < 10) {
            return Err(format!("only {} points found on ring {i}", rs.len()));
        }
        let outer = median(&found[5]);
        let r = |i: usize| median(&found[i]) / outer;
        let next = Rings { bull50: rings.bull50, bull25: r(1), treble_inner: r(2), treble_outer: r(3), double_inner: r(4) };
        let moved = radii(&next).iter().zip(radii(&rings)).map(|(a, b)| (a - b).abs()).fold((outer - 1.0).abs(), f64::max);
        rings = next;
        if moved * MM_PER_UNIT < 0.05 {
            let fits = each_camera(imgs, &homs, |img, h| refine(img, h, &rings));
            let fits = fits.into_iter().enumerate().map(|(i, f)| f.map_err(|e| format!("camera {i}: {e}"))).collect::<Result<_, _>>()?;
            return Ok((rings, fits));
        }
    }
    Err("the rings didn't settle".into())
}

/// f on every camera, one thread each.
fn each_camera<T: Send>(imgs: &[Gray], homs: &[H], f: impl Fn(Gray, &H) -> T + Sync) -> Vec<T> {
    std::thread::scope(|s| {
        let jobs: Vec<_> = imgs.iter().zip(homs).map(|(img, h)| s.spawn(|| f(*img, h))).collect();
        jobs.into_iter().map(|j| j.join().expect("calibration thread panicked")).collect()
    })
}

/// A point on one of the board's edges and the direction across it; ring is the wire circle it is
/// on (an index into `radii`), -1 on a radial wire.
#[derive(Debug, Clone, Copy)]
struct EdgeSample {
    at: Pt,
    normal: Pt,
    ring: i32,
}

/// A board edge and where in the image it was found, with the direction across the edge there
/// (only that direction is measured: along the edge it could be anywhere), and how far outwards
/// that is from where the homography it was looked for with put it, in board units.
#[derive(Debug, Clone, Copy)]
struct EdgeHit {
    edge: EdgeSample,
    image: Pt,
    normal: Pt,
    shift: f64,
}

impl EdgeHit {
    /// How far h puts the edge from where it was found, across the edge, in pixels.
    fn off(&self, h: &H) -> f64 {
        let p = apply(h, self.edge.at);
        ((p.x - self.image.x) * self.normal.x + (p.y - self.image.y) * self.normal.y).abs()
    }
}

/// Half a wire's width in board units (about 1.4 mm across).
const WIRE_HALF: f64 = 0.004;

/// How far past the search window, in pixels, the shades an edge parts are fitted.
const EDGE_REACH: f64 = 3.0;

/// Where in img each of the board's edges lies, within window pixels across it of where h puts it.
fn find_edges(img: Gray, h: &H, rings: &Rings, window: f64) -> Vec<EdgeHit> {
    let shade = region_shades(img, h, rings);
    let mut found = Vec::new();
    for s in board_edges(rings) {
        let side = |d: f64| shade[region_at(rings, Pt::new(s.at.x + d * s.normal.x, s.at.y + d * s.normal.y))];
        let want = side(0.012) - side(-0.012);
        if want.abs() < 15.0 {
            continue; // the two sides look alike: no edge to see
        }
        let Some((q, n, l)) = image_normal(h, &s) else { continue };
        let mut profile = Vec::new(); // the brightness along the normal, every half pixel
        let mut t = -window - EDGE_REACH;
        while t <= window + EDGE_REACH {
            profile.push(img.sample(Pt::new(q.x + t * n.x, q.y + t * n.y)).unwrap_or(f64::NAN));
            t += 0.5;
        }
        if let Some(t) = locate_edge(&profile, window, 2.0 * WIRE_HALF * l / 0.01, want) {
            found.push(EdgeHit { edge: s, image: Pt::new(q.x + t * n.x, q.y + t * n.y), normal: n, shift: t * 0.01 / l });
        }
    }
    found
}

/// Where h puts the edge sample s, the direction across its edge in the image (perpendicular to
/// the edge's image, not the image of its normal, which perspective slants) towards its outer side,
/// and how many pixels 0.01 board units across the edge are there.
fn image_normal(h: &H, s: &EdgeSample) -> Option<(Pt, Pt, f64)> {
    let q = apply(h, s.at);
    let along = apply(h, Pt::new(s.at.x - 0.01 * s.normal.y, s.at.y + 0.01 * s.normal.x));
    let out = apply(h, Pt::new(s.at.x + 0.01 * s.normal.x, s.at.y + 0.01 * s.normal.y));
    let (tx, ty) = (along.x - q.x, along.y - q.y);
    let len = tx.hypot(ty);
    if len == 0.0 {
        return None;
    }
    let mut n = Pt::new(ty / len, -tx / len);
    let mut l = (out.x - q.x) * n.x + (out.y - q.y) * n.y;
    if l < 0.0 {
        (n, l) = (Pt::new(-n.x, -n.y), -l);
    }
    Some((q, n, l))
}

/// The homography that puts every edge point on the line through where its edge was found, across
/// the found direction, by least squares (linear in h: n·h(p) = n·q, times h's denominator), with
/// both point sets normalised first like `fit_homography`.
fn fit_to_edges(es: &[EdgeHit]) -> Result<H, String> {
    let src: Vec<Pt> = es.iter().map(|e| e.edge.at).collect();
    let dst: Vec<Pt> = es.iter().map(|e| e.image).collect();
    let (ns, ts) = normalise(&src);
    let (nd, td) = normalise(&dst); // a scale and a shift: directions stay as they are
    let mut ls = LeastSquares::new(8);
    for ((e, s), d) in es.iter().zip(&ns).zip(&nd) {
        let (x, y, nx, ny) = (s.x, s.y, e.normal.x, e.normal.y);
        let dd = nx * d.x + ny * d.y;
        ls.add(&[nx * x, nx * y, nx, ny * x, ny * y, ny, -dd * x, -dd * y, dd]);
    }
    denormalise(&ls.solve()?, &ts, &td)
}

/// Where along profile (samples every half pixel from -window-EDGE_REACH) the board's edge lies,
/// within ±window: the centre c of the step from one shade, through a wire `wide` pixels wide, to
/// another, the three shades fitted by least squares over the whole profile (every c judged on the
/// same samples: judged only near itself, a calm patch beside a soft edge would beat the edge). A
/// wire is brighter or darker than both its sides, so the strongest change is at one of its sides,
/// not its centre: fitting the wire keeps the edge from sitting half a wire off. The step must go
/// the way want says by at least 12 levels, which also keeps a narrow ring's other side out (its
/// step goes the other way). The fit that explains the profile best wins.
fn locate_edge(profile: &[f64], window: f64, wide: f64, want: f64) -> Option<f64> {
    let at = |i: usize| -window - EDGE_REACH + 0.5 * i as f64;
    // how much of the 1.5 px the sample at t sees falls inside, on the wire and outside
    let cover = |t: f64, c: f64| {
        let (lo, hi) = (t - 0.75, t + 0.75);
        let inside = (hi.min(c - wide / 2.0) - lo).max(0.0) / 1.5;
        let outside = (hi - lo.max(c + wide / 2.0)).max(0.0) / 1.5;
        [inside, 1.0 - inside - outside, outside]
    };
    let (mut best, mut best_score) = (0.0, f64::INFINITY);
    let mut c = -window;
    while c <= window {
        // The normal equations a·sh = b for the three shades, summed in place
        let (mut a, mut b, mut vv, mut n) = ([[0.0; 3]; 3], [0.0; 3], 0.0, 0.0);
        for (i, &v) in profile.iter().enumerate().filter(|(_, v)| !v.is_nan()) {
            let row = cover(at(i), c);
            for r in 0..3 {
                for k in 0..3 {
                    a[r][k] += row[r] * row[k];
                }
                b[r] += row[r] * v;
            }
            vv += v * v;
            n += 1.0;
        }
        if n >= 6.0 {
            let mut reg = a;
            (0..3).for_each(|r| reg[r][r] += 1e-3); // a wire too thin to see still solves
            if let Some(sh) = solve3(&reg, &b).filter(|sh| (sh[2] - sh[0]) * want.signum() >= 12.0) {
                // the squared residual, Σ(v − row·sh)², from the same sums
                let mut ssd = vv;
                for r in 0..3 {
                    ssd -= 2.0 * sh[r] * b[r];
                    for k in 0..3 {
                        ssd += sh[r] * a[r][k] * sh[k];
                    }
                }
                if ssd / n < best_score {
                    (best, best_score) = (c, ssd / n);
                }
            }
        }
        c += 0.25;
    }
    best_score.is_finite().then_some(best)
}

/// x with m·x = v, by Cramer's rule; `None` when m is singular.
fn solve3(m: &[[f64; 3]; 3], v: &[f64; 3]) -> Option<[f64; 3]> {
    let det3 = |m: &[[f64; 3]; 3]| {
        m[0][0] * (m[1][1] * m[2][2] - m[1][2] * m[2][1]) - m[0][1] * (m[1][0] * m[2][2] - m[1][2] * m[2][0]) + m[0][2] * (m[1][0] * m[2][1] - m[1][1] * m[2][0])
    };
    let d = det3(m);
    if d.abs() < 1e-12 {
        return None;
    }
    Some(std::array::from_fn(|c| {
        let mut mc = *m;
        (0..3).for_each(|r| mc[r][c] = v[r]);
        det3(&mc) / d
    }))
}

/// Each region's mean gray in img through h, sampled away from its edges (0 for one not seen).
fn region_shades(img: Gray, h: &H, rings: &Rings) -> [f64; REGIONS] {
    let (mut sums, mut counts) = ([0.0; REGIONS], [0.0; REGIONS]);
    let rs = [rings.bull50 / 2.0, (rings.bull50 + rings.bull25) / 2.0, 0.3, 0.45, (rings.treble_inner + rings.treble_outer) / 2.0, 0.78, (rings.double_inner + 1.0) / 2.0, 1.1];
    for r in rs {
        for k in 0..80 {
            let a = (k as f64 + 0.25) * 2.0 * std::f64::consts::PI / 80.0; // off the radial wires
            let p = Pt::new(r * a.cos(), r * a.sin());
            if let Some(v) = img.sample(apply(h, p)) {
                let reg = region_at(rings, p);
                sums[reg] += v;
                counts[reg] += 1.0;
            }
        }
    }
    std::array::from_fn(|i| if counts[i] > 0.0 { sums[i] / counts[i] } else { 0.0 })
}

/// Points on the board's edges with the direction across each: the outer bull's, the treble and
/// double rings' circles, and the radial wires between the beds (away from the rings and the bull,
/// where four colours meet).
fn board_edges(rings: &Rings) -> Vec<EdgeSample> {
    let mut out = Vec::new();
    for (i, r) in radii(rings).into_iter().enumerate().skip(1) {
        // the inner bull's wire is too small to see
        let n = if i == 1 { 24 } else { 120 };
        for k in 0..n {
            let a = (k as f64 + 0.5) * 2.0 * std::f64::consts::PI / n as f64;
            let (c, s) = (a.cos(), a.sin());
            out.push(EdgeSample { at: Pt::new(r * c, r * s), normal: Pt::new(c, s), ring: i as i32 });
        }
    }
    for k in 0..20 {
        let a = std::f64::consts::FRAC_PI_2 - k as f64 * 2.0 * super::HALF - super::HALF; // the wire between two segments
        let (c, s) = (a.cos(), a.sin());
        for (from, to) in [(0.16, 0.55), (0.66, 0.93)] {
            let mut r = from;
            while r <= to {
                out.push(EdgeSample { at: Pt::new(r * c, r * s), normal: Pt::new(-s, c), ring: -1 });
                r += 0.03;
            }
        }
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::calibrate::synth::{rig, Noise};
    use crate::calibrate::{click_points, from_clicks};
    use crate::geometry::ImagePoint;

    /// Sloppy clicks (up to 4 px off) refined on the board's own edges land within a pixel or so
    /// of the true camera, much closer than the clicks alone.
    #[test]
    fn refine_fits_the_boards_edges() {
        let mut rng = Noise::new(61);
        for cam in rig(1280, 720) {
            let pix = cam.render(1.0, 2.0, &mut rng);
            let clicks: Vec<ImagePoint> = click_points()
                .iter()
                .map(|b| {
                    let q = cam.project(Pt::new(b.x, b.y));
                    ImagePoint::new(q.x + (rng.normal() * 2.0).clamp(-4.0, 4.0), q.y + (rng.normal() * 2.0).clamp(-4.0, 4.0))
                })
                .collect();
            let clicked = from_clicks(&clicks).unwrap();
            let refined = refine(cam.gray(&pix), &clicked.homography, &Rings::REGULATION).unwrap();
            let (before, after) = (cam.error(&clicked), cam.error(&refined));
            println!("clicks: worst {before:.2} px off; refined on {} edges (fit {:.2} px): worst {after:.2} px off", refined.points, refined.error_px);
            assert!(after <= 1.5 && after <= before / 2.0, "refined {after:.2} px off, clicks alone {before:.2} px");
        }
    }

    #[test]
    fn refine_needs_a_board() {
        let cam = &rig(640, 360)[0];
        let blank = vec![128; 640 * 360];
        assert!(refine(cam.gray(&blank), &cam.board, &Rings::REGULATION).is_err());
    }

    /// A board whose rings aren't the regulation sizes (the owner's, measured): `fit_rings` finds
    /// them from the cameras, starting from the regulation sizes, and fits every camera to them.
    #[test]
    fn fit_rings_measures_the_board() {
        let want = Rings { bull50: 0.037, bull25: 0.0949, treble_inner: 0.5586, treble_outer: 0.6214, double_inner: 0.9368 };
        let mut cams = rig(1280, 720);
        let pix: Vec<Vec<u8>> = cams.iter_mut().map(|c| {
            c.rings = want;
            c.render(1.0, 2.0, &mut Noise::new(1))
        }).collect();
        let imgs: Vec<Gray> = cams.iter().zip(&pix).map(|(c, p)| c.gray(p)).collect();
        let homs: Vec<H> = cams.iter().map(|c| c.board).collect();
        let (got, fits) = fit_rings(&imgs, &homs, Rings::REGULATION).unwrap();
        for (i, (g, w)) in radii(&got).iter().zip(radii(&want)).enumerate() {
            assert!((g - w).abs() * MM_PER_UNIT <= 0.3, "wire {i} at {:.2} mm, want {:.2}", g * MM_PER_UNIT, w * MM_PER_UNIT);
        }
        for (cam, fit) in cams.iter().zip(&fits) {
            for p in [Pt::new(0.0, 0.0), Pt::new(0.6, 0.0), Pt::new(0.0, -0.95), Pt::new(-0.7, 0.7)] {
                let (q, t) = (apply(&fit.homography, p), apply(&cam.board, p));
                assert!((q.x - t.x).hypot(q.y - t.y) <= 0.5, "{p:?} {:.2} px off", (q.x - t.x).hypot(q.y - t.y));
            }
        }
    }
}
