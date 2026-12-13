//! Finding the board in a camera's view from one click, or from an earlier calibration.

use super::conic::{ellipses, view_from_circle};
use super::plane::{apply, inverse, mul, Pt, DEGENERATE, H};
use super::refine::refine;
use super::{radii, region_at, Fit, Gray, HALF};
use crate::geometry::ImagePoint;
use crate::scoring::{number_at, Rings};
use std::f64::consts::PI;

/// The most an automatic calibration's edges may miss it by on average. A good fit misses by
/// about 0.25 px on the synthetic board and 0.7–1.1 px on real cameras (their edges are softer),
/// while a homography bent to a strongly distorting lens misses by 1.4 px and the board by 7.
const MAX_AUTO_ERROR_PX: f64 = 1.25;

/// The fewest board edges an automatic calibration must rest on. A good one finds 690–910 of the
/// 1100 (synthetic and real). One at the wrong scale can still fit the edges it finds closely
/// (rings on other rings) but finds far fewer: 330–560 on real cameras 10–25 % off.
const MIN_AUTO_POINTS: usize = 600;

/// The most the board may look turned, in board terms, since the calibration `from_previous`
/// remembers the 20 from. The dark beds are 36° apart, so past 18° the nearest is the wrong one;
/// refusing past 9° leaves a margin either side, and only a turn of 27° or more (far more than a
/// camera knocked on its mount) gives a calibration turned by two segments.
const MAX_TURN: f64 = 9.0 * PI / 180.0;

/// A camera's calibration found in img (its view of the empty board) from one click anywhere on
/// the 20's bed:
///
///  1. The bull: every radial wire and bed edge points at it, so each strong edge votes along its
///     line and the bull is where the votes pile up.
///  2. The board's view up to its rotation: along each ray from the bull the rings' edges are
///     matched, the ellipses many rays' outer edges lie on are found, and of those the one that,
///     taken as a circle round the bull and scaled, puts every ring where the image changes most.
///  3. The rotation: towards the click, then to where the beds' alternating colours line up. The
///     20's bed is dark, so a click on the light 1 or 5 is refused.
///  4. Precision: hundreds of the board's edges are fitted (`refine`).
///  5. Checks: enough edges found, closely fitted, and the click on the 20's bed of the result.
///
/// The board looks the same turned by a segment, so the click is all that says where the 20 is: a
/// click on another dark bed (the 12 or 18) gives a calibration turned by two segments that no
/// check here can tell.
pub fn auto_calibrate(img: Gray, twenty: ImagePoint, rings: &Rings) -> Result<Fit, String> {
    let fit = locate(img, rings, |small, bull, turned| {
        // The rotation that puts the 20 (the board's +y) towards the click, to a quarter degree
        let want = (twenty.y / 2.0 - bull.y).atan2(twenty.x / 2.0 - bull.x);
        let (mut rho, mut best_diff) = (0.0, f64::INFINITY);
        let mut r = 0.0;
        while r < 2.0 * PI {
            let q = apply(&turned(r), Pt::new(0.0, 0.78));
            let d = angle_apart((q.y - bull.y).atan2(q.x - bull.x), want);
            if d < best_diff {
                (rho, best_diff) = (r, d);
            }
            r += PI / 720.0;
        }
        // Then the beds' own pattern: the click is somewhere on the 20's bed, so within half a
        // segment of where the beds' colours line up best
        let (rho, dark) = align_beds(small, turned, rho);
        if !dark {
            return Err("the clicked bed isn't dark, and the 20's is: click the 20".into());
        }
        Ok(rho)
    })?;
    // The click must be on the 20's bed of what was found (a click off the board still gives a rotation)
    let p = apply(&inverse(&fit.homography).ok_or(DEGENERATE)?, Pt::new(twenty.x, twenty.y));
    let r = p.x.hypot(p.y);
    if number_at(crate::geometry::BoardPoint { x: p.x, y: p.y }) != 20 || r <= rings.bull25 || r > 1.0 {
        return Err("the click isn't on the 20's bed of the board found: click the 20".into());
    }
    Ok(fit)
}

/// A camera's calibration found in img as `auto_calibrate` finds it, but with no click: the 20 is
/// the dark bed in the direction (from the bull) where previous, an earlier calibration of the
/// same camera, had it. The camera may have moved since; a board that looks turned by more than
/// `MAX_TURN` is refused, as the dark bed meant can't be told for sure.
pub fn from_previous(img: Gray, previous: &H, rings: &Rings) -> Result<Fit, String> {
    let (b0, t0) = (apply(previous, Pt::new(0.0, 0.0)), apply(previous, Pt::new(0.0, 0.78)));
    let want = (t0.y - b0.y).atan2(t0.x - b0.x);
    if !want.is_finite() || inverse(previous).is_none() {
        return Err("the previous calibration isn't a view of the board".into());
    }
    // The board up to two segments: its +y on some dark bed
    let fit = locate(img, rings, |small, _, turned| {
        let (rho, dark) = align_beds(small, turned, 0.0);
        Ok(if dark { rho } else { rho + 2.0 * HALF })
    })?;
    let h = fit.homography;
    let bull = apply(&h, Pt::new(0.0, 0.0));
    // The board angle (clockwise from h's +y) that h shows in the direction of the old 20
    let (mut phi, mut best_diff) = (0.0, f64::INFINITY);
    for k in 0..7200 {
        let a = k as f64 * 2.0 * PI / 7200.0;
        let q = apply(&h, Pt::new(0.78 * a.sin(), 0.78 * a.cos()));
        let d = angle_apart((q.y - bull.y).atan2(q.x - bull.x), want);
        if d < best_diff {
            (phi, best_diff) = (a, d);
        }
    }
    let dark_apart = 4.0 * HALF;
    let nearest = (phi / dark_apart).round() * dark_apart;
    let turn = phi - nearest;
    if turn.abs() > MAX_TURN {
        let off = turn.to_degrees().abs();
        return Err(format!("the board looks turned since the last calibration (its 20 now {off:.0}° off a dark bed, 9° allowed): click the 20"));
    }
    // h turned so its +y is the dark bed `nearest` clockwise
    let r = [nearest.cos(), nearest.sin(), 0.0, -nearest.sin(), nearest.cos(), 0.0, 0.0, 0.0, 1.0];
    Ok(Fit { homography: mul(&h, &r), ..fit }) // the fit's edges don't change: the board's are two-segment symmetric
}

/// The board found in img and fitted to its edges, turned by rotation: given the half-size image,
/// the bull in it and the board's view turned by any angle, how far to turn it.
fn locate(img: Gray, rings: &Rings, rotation: impl FnOnce(Gray, Pt, &dyn Fn(f64) -> H) -> Result<f64, String>) -> Result<Fit, String> {
    let pix = halve(img);
    let small = Gray { width: img.width / 2, height: img.height / 2, pix: &pix };
    let bull = find_bull(small)?;
    let view = fit_view(small, bull)?;
    let turned = |r: f64| mul(&view, &[r.cos(), -r.sin(), 0.0, r.sin(), r.cos(), 0.0, 0.0, 0.0, 1.0]);
    let rho = rotation(small, bull, &turned)?;
    let h0 = mul(&[2.0, 0.0, 0.0, 0.0, 2.0, 0.0, 0.0, 0.0, 1.0], &turned(rho));
    let fit = refine(img, &h0, rings)?;
    if fit.error_px > MAX_AUTO_ERROR_PX || fit.points < MIN_AUTO_POINTS {
        return Err(format!("the board fits poorly ({} edges, {:.2} px off): calibrate by hand", fit.points, fit.error_px));
    }
    Ok(fit)
}

/// How far apart two angles are, in [0, π].
fn angle_apart(a: f64, b: f64) -> f64 {
    let d = a - b;
    (d - (d / (2.0 * PI)).round() * 2.0 * PI).abs()
}

/// The rotation within half a segment of rho at which the beds' alternating colours part most
/// (the darker beds' mean apart from the lighter ones'), and whether the 20's bed is the darker kind.
fn align_beds(img: Gray, turned: &dyn Fn(f64) -> H, rho: f64) -> (f64, bool) {
    let (mut best, mut best_sep, mut dark) = (rho, -1.0, false);
    let mut r = rho - HALF;
    while r <= rho + HALF {
        let h = turned(r);
        let (mut sum, mut n) = ([0.0; 2], [0.0; 2]);
        for rad in [0.3, 0.45, 0.78, 0.86] {
            for k in 0..200 {
                let a = (k as f64 + 0.5) * 2.0 * PI / 200.0;
                let p = Pt::new(rad * a.cos(), rad * a.sin());
                if let Some(v) = img.sample(apply(&h, p)) {
                    let parity = (region_at(&Rings::REGULATION, p) - 3) % 2; // all single beds
                    sum[parity] += v;
                    n[parity] += 1.0;
                }
            }
        }
        if n[0] > 0.0 && n[1] > 0.0 {
            let (m0, m1) = (sum[0] / n[0], sum[1] / n[1]);
            if (m0 - m1).abs() > best_sep {
                (best, best_sep, dark) = (r, (m0 - m1).abs(), m0 < m1);
            }
        }
        r += PI / 1800.0;
    }
    (best, dark)
}

/// img at half the size, each pixel the mean of four.
fn halve(img: Gray) -> Vec<u8> {
    let (w, h, s) = (img.width / 2, img.height / 2, img.width);
    let mut out = vec![0; w * h];
    for y in 0..h {
        for x in 0..w {
            let i = 2 * y * s + 2 * x;
            let sum = img.pix[i] as u32 + img.pix[i + 1] as u32 + img.pix[i + s] as u32 + img.pix[i + s + 1] as u32;
            out[y * w + x] = (sum / 4) as u8;
        }
    }
    out
}

/// Where the lines along the image's strongest edges meet most.
fn find_bull(img: Gray) -> Result<Pt, String> {
    let (w, h) = (img.width, img.height);
    let at = |x: usize, y: usize| img.pix[y * w + x] as f64;
    struct Edge {
        x: f64,
        y: f64,
        dx: f64,
        dy: f64,
        m: f64,
    }
    let mut edges = Vec::new();
    for y in 1..h.saturating_sub(1) {
        for x in 1..w.saturating_sub(1) {
            let gx = at(x + 1, y - 1) + 2.0 * at(x + 1, y) + at(x + 1, y + 1) - at(x - 1, y - 1) - 2.0 * at(x - 1, y) - at(x - 1, y + 1);
            let gy = at(x - 1, y + 1) + 2.0 * at(x, y + 1) + at(x + 1, y + 1) - at(x - 1, y - 1) - 2.0 * at(x, y - 1) - at(x + 1, y - 1);
            let m = gx.hypot(gy);
            if m > 0.0 {
                edges.push(Edge { x: x as f64, y: y as f64, dx: -gy / m, dy: gx / m, m });
            }
        }
    }
    if edges.len() < 100 {
        return Err("no board in the image".into());
    }
    edges.sort_by(|a, b| b.m.total_cmp(&a.m));
    edges.truncate(edges.len() / 25); // the strongest 4 %
    let mut votes = vec![0.0; w * h];
    let reach = 0.6 * w.min(h) as f64;
    for e in &edges {
        let mut t = -reach;
        while t <= reach {
            // truncated towards zero, so just left of or above the image still counts
            let (x, y) = ((e.x + t * e.dx) as i64, (e.y + t * e.dy) as i64);
            if x >= 0 && (x as usize) < w && y >= 0 && (y as usize) < h {
                votes[y as usize * w + x as usize] += 1.0;
            }
            t += 1.0;
        }
    }
    // The densest 9×9 spot, then its centre of votes
    let (mut best, mut bx, mut by) = (-1.0, 0, 0);
    for y in 4..h.saturating_sub(4) {
        for x in 4..w.saturating_sub(4) {
            let sum: f64 = (y - 4..=y + 4).flat_map(|yy| (x - 4..=x + 4).map(move |xx| (xx, yy))).map(|(xx, yy)| votes[yy * w + xx]).sum();
            if sum > best {
                (best, bx, by) = (sum, x, y);
            }
        }
    }
    let (mut sx, mut sy, mut n) = (0.0, 0.0, 0.0);
    for yy in by - 4..=by + 4 {
        for xx in bx - 4..=bx + 4 {
            let v = votes[yy * w + xx];
            (sx, sy, n) = (sx + v * (xx as f64 + 0.5), sy + v * (yy as f64 + 0.5), n + v);
        }
    }
    Ok(Pt::new(sx / n, sy / n))
}

/// The board's view round the bull, without its rotation (the 20 is wherever). Along any ray from
/// the bull the brightness changes only at the rings (a bed keeps its colour along the ray), so each
/// ray is matched to the rings' radii, stretched by perspective along it. The double ring's outer
/// edge found on every ray gives the board's outer circle as the camera sees it (an ellipse), which
/// with the bull fixes the view.
fn fit_view(img: Gray, bull: Pt) -> Result<H, String> {
    let h = img.height as f64;
    let rs = radii(&Rings::REGULATION); // close enough to find the view: refine fits the rest
    let mut outer = Vec::new();
    for k in 0..180 {
        let a = k as f64 * 2.0 * PI / 180.0;
        let (dx, dy) = (a.cos(), a.sin());
        // The brightness change along the ray, a pixel apart
        let max_t = (0.7 * h) as usize;
        let mut change = vec![0.0; max_t];
        let along = |s: f64| img.sample(Pt::new(bull.x + s * dx, bull.y + s * dy));
        for (t, c) in change.iter_mut().enumerate().take(max_t.saturating_sub(1)).skip(2) {
            if let (Some(p), Some(q)) = (along(t as f64 + 1.0), along(t as f64 - 1.0)) {
                *c = (p - q).abs();
            }
        }
        let at = |t: f64| {
            let i = t as usize;
            if i < 1 || i + 1 >= change.len() {
                return 0.0;
            }
            change[i].max(change[i + 1]) // a ring's edge to the pixel
        };
        // t(r) = alpha·r / (1 + beta·r): a line through the bull, seen in perspective
        let (mut best, mut best_outer) = (0.0, 0.0);
        let mut alpha = 0.08 * h;
        while alpha <= 0.8 * h {
            let mut beta = -0.6;
            while beta <= 0.6001 {
                let t = |r: f64| alpha * r / (1.0 + beta * r);
                let v: f64 = rs[1..].iter().map(|&r| at(t(r))).sum();
                if v > best {
                    (best, best_outer) = (v, t(1.0));
                }
                beta += 0.02;
            }
            alpha += 0.5;
        }
        if best > 60.0 && best_outer > 0.0 {
            outer.push(Pt::new(bull.x + best_outer * dx, bull.y + best_outer * dy));
        }
    }
    // The ellipse that, as a circle round the bull, puts the board's rings where the image changes most
    let mut best: Option<(H, f64)> = None;
    for q in ellipses(&outer, bull)? {
        let Ok(view) = view_from_circle(&q, bull) else { continue };
        let (scale, score) = scale_of(img, &view);
        if best.is_none_or(|(_, s)| score > s) {
            best = Some((mul(&view, &scale), score));
        }
    }
    best.map(|(h, _)| h).ok_or_else(|| "the board's outer ring and the bull don't fit together".into())
}

/// The scaling that makes view (in which some circle round the bull is the unit circle: the
/// double ring, or as often a bright rim round the numbers) one in which the double ring is. The
/// brightness change across each circle round the bull, averaged over every direction (so numbers
/// and logos fade out), is matched to the board's rings. Also how well they matched (the mean change
/// at the rings: a view that isn't the board's smears them).
fn scale_of(img: Gray, view: &H) -> (H, f64) {
    const STEP: f64 = 0.002;
    let change: Vec<f64> = (0..900)
        .map(|i| {
            let rho = i as f64 * STEP;
            let (mut sum, mut n) = (0.0, 0.0);
            for k in 0..360 {
                let a = (k as f64).to_radians();
                let (c, s) = (a.cos(), a.sin());
                let p = img.sample(apply(view, Pt::new((rho + 0.006) * c, (rho + 0.006) * s)));
                let q = img.sample(apply(view, Pt::new((rho - 0.006) * c, (rho - 0.006) * s)));
                if let (Some(p), Some(q)) = (p, q) {
                    (sum, n) = (sum + (p - q).abs(), n + 1.0);
                }
            }
            if n > 0.0 { sum / n } else { 0.0 }
        })
        .collect();
    let at = |rho: f64| change.get((rho / STEP).round() as usize).copied().unwrap_or(0.0);
    let rs = radii(&Rings::REGULATION);
    let (mut best_r, mut best) = (1.0, -1.0);
    let mut r = 0.6;
    while r <= 1.7 {
        // the unit circle is the board's circle of radius r
        let v: f64 = rs[1..].iter().map(|w| at(w / r)).sum();
        if v > best {
            (best_r, best) = (r, v);
        }
        r += 0.001;
    }
    ([1.0 / best_r, 0.0, 0.0, 0.0, 1.0 / best_r, 0.0, 0.0, 0.0, 1.0], best)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::calibrate::synth::{posed, rig, Camera, Noise};

    fn click(cam: &Camera, on: Pt) -> ImagePoint {
        let q = cam.project(on);
        ImagePoint::new(q.x, q.y)
    }

    /// One click on the 20's bed: the board found and fitted to within a pixel or so of the true
    /// camera, over the rig's cameras, other poses, exposure, noise and some lens distortion. A
    /// click off the 20, or a lens no homography can follow, fails instead of calibrating wrong.
    #[test]
    fn calibrates_from_a_click_on_the_20() {
        let rig = rig(1280, 720);
        let p = |x, y| Pt::new(x, y);
        let cases: Vec<(&str, &Camera, f64, f64, Pt, bool)> = vec![
            ("rig 0", &rig[0], 1.0, 2.0, p(0.03, 0.78), true),
            ("rig 1", &rig[1], 1.0, 2.0, p(0.03, 0.78), true),
            ("rig 2", &rig[2], 1.0, 2.0, p(0.03, 0.78), true),
            ("near the edge of the 20's bed", &rig[0], 1.0, 2.0, p(0.055, 0.45), true),
            ("dark exposure", &rig[1], 0.55, 2.0, p(0.0, 0.8), true),
            ("bright exposure", &rig[2], 1.3, 2.0, p(0.0, 0.8), true),
            ("noisy", &rig[0], 1.0, 8.0, p(0.0, 0.8), true),
            ("click on the 1", &rig[0], 1.0, 2.0, p(0.28, 0.72), false),
            ("click on the 5", &rig[0], 1.0, 2.0, p(-0.28, 0.72), false),
        ];
        let posed_cases = [
            ("small and off centre", posed(200.0, 0.8, 0.1, 420.0, 300.0, 0.4, 0.0), true),
            ("steep, strong perspective", posed(330.0, 0.55, 0.35, 640.0, 380.0, -1.2, 0.0), true),
            ("slight barrel distortion", posed(300.0, 0.75, 0.2, 600.0, 360.0, 2.0, -0.02), true),
            ("strong barrel distortion", posed(300.0, 0.75, 0.2, 600.0, 360.0, 2.0, -0.15), false),
        ];
        let cases = cases.into_iter().chain(posed_cases.iter().map(|(n, c, ok)| (*n, c, 1.0, 2.0, p(0.0, 0.8), *ok)));
        let mut rng = Noise::new(71);
        let mut failed = Vec::new();
        for (name, cam, gain, noise, on, ok) in cases {
            let pix = cam.render(gain, noise, &mut rng);
            match (auto_calibrate(cam.gray(&pix), click(cam, on), &Rings::REGULATION), ok) {
                (Ok(fit), true) => {
                    let off = cam.error(&fit);
                    println!("{name}: {} edges, fit {:.2} px, worst {off:.2} px off", fit.points, fit.error_px);
                    if off > 1.5 {
                        failed.push(format!("{name}: {off:.2} px off"));
                    }
                }
                (Err(e), true) => failed.push(format!("{name}: {e}")),
                (Ok(fit), false) => failed.push(format!("{name}: calibrated ({:.2} px off) where it should refuse", cam.error(&fit))),
                (Err(e), false) => println!("{name}: refused: {e}"),
            }
        }
        assert!(failed.is_empty(), "{failed:#?}");
    }

    /// Calibrating again from where the last calibration had the 20, with no click: found while the
    /// camera has moved (its view shifted) and the board looks turned by less than 9° since, and
    /// refused past that (within and beyond ±18°) rather than risk picking another dark bed.
    #[test]
    fn calibrates_again_from_the_previous_calibration() {
        let (s, squash, p, cx, cy, turn) = (300.0, 0.75, 0.2, 600.0, 360.0, 0.4);
        let now = posed(s, squash, p, cx, cy, turn, 0.0);
        let pix = now.render(1.0, 2.0, &mut Noise::new(77));
        // (name, the view's shift since in px, the board's turn since in degrees, found)
        let cases = [
            ("unmoved", 0.0, 0.0, 0.0, true),
            ("shifted", 70.0, -40.0, 0.0, true),
            ("turned 5°", 0.0, 0.0, 5.0, true),
            ("shifted and turned -6°", -50.0, 30.0, -6.0, true),
            ("turned 15°", 0.0, 0.0, 15.0, false),
            ("shifted and turned 20°", 40.0, 0.0, 20.0, false),
            ("turned -25°", 0.0, 0.0, -25.0, false),
        ];
        let mut failed = Vec::new();
        for (name, dx, dy, deg, ok) in cases {
            let before = posed(s, squash, p, cx - dx, cy - dy, turn - f64::to_radians(deg), 0.0);
            match (from_previous(now.gray(&pix), &before.board, &Rings::REGULATION), ok) {
                (Ok(fit), true) => {
                    let off = now.error(&fit);
                    println!("{name}: {} edges, fit {:.2} px, worst {off:.2} px off", fit.points, fit.error_px);
                    if off > 1.5 {
                        failed.push(format!("{name}: {off:.2} px off"));
                    }
                }
                (Err(e), true) => failed.push(format!("{name}: {e}")),
                (Ok(fit), false) => failed.push(format!("{name}: calibrated ({:.2} px off) where it should refuse", now.error(&fit))),
                (Err(e), false) => println!("{name}: refused: {e}"),
            }
        }
        // And from each of the rig's cameras' own calibrations, every one turned differently
        let mut rng = Noise::new(79);
        for (i, cam) in rig(1280, 720).iter().enumerate() {
            let pix = cam.render(1.0, 2.0, &mut rng);
            match from_previous(cam.gray(&pix), &cam.board, &Rings::REGULATION) {
                Ok(fit) if cam.error(&fit) <= 1.5 => {}
                Ok(fit) => failed.push(format!("rig {i}: {:.2} px off", cam.error(&fit))),
                Err(e) => failed.push(format!("rig {i}: {e}")),
            }
        }
        assert!(failed.is_empty(), "{failed:#?}");
    }

    #[test]
    fn needs_a_board() {
        let mut rng = Noise::new(73);
        let pix: Vec<u8> = (0..1280 * 720).map(|_| (110.0 + rng.normal() * 5.0) as u8).collect();
        let cam = &rig(1280, 720)[0];
        assert!(auto_calibrate(cam.gray(&pix), ImagePoint::new(640.0, 200.0), &Rings::REGULATION).is_err());
    }

    /// A click off the board (here the image's corners) gives the rotation nothing: refused,
    /// whatever bed the direction it points in happens to cross.
    #[test]
    fn needs_the_click_on_the_board() {
        let mut rng = Noise::new(75);
        for (i, cam) in rig(1280, 720).iter().enumerate() {
            let pix = cam.render(1.0, 2.0, &mut rng);
            for (x, y) in [(0.0, 0.0), (1279.0, 0.0), (0.0, 719.0), (1279.0, 719.0)] {
                if let Ok(fit) = auto_calibrate(cam.gray(&pix), ImagePoint::new(x, y), &Rings::REGULATION) {
                    panic!("camera {i}: calibrated (fit {:.2} px) from a click at ({x}, {y})", fit.error_px);
                }
            }
        }
    }
}
