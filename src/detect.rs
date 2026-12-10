//! One camera's read of a dart: its line and tip, from the board before and after it landed.

use crate::geometry::{BoardPoint, Homography, ImagePoint};
use opencv::core::{self, Mat, Point, Point2f, Point3f, Rect, Scalar, Size, Vec2f, Vector};
use opencv::prelude::*;
use opencv::{calib3d, imgproc};

pub type Result<T> = opencv::Result<T>;

/// Settings that do not scale with the board.
#[derive(Debug, Clone, Copy)]
pub struct Params {
    pub motion_scale: i32,
    pub motion_kernel: i32,
    pub motion_threshold: f64,
    pub detection_kernel: i32,
    pub detection_threshold: f64,
    pub min_new_ratio: f64,
}

impl Default for Params {
    fn default() -> Self {
        Self {
            motion_scale: 4,
            motion_kernel: 3,
            motion_threshold: 16.0,
            detection_kernel: 5,
            detection_threshold: 16.0,
            min_new_ratio: 0.6,
        }
    }
}

/// The image edge the dart's tip points to.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum TipEdge {
    Bottom,
    Top,
    Right,
    Left,
}

impl TipEdge {
    pub fn of(d: (f64, f64)) -> TipEdge {
        let (dx, dy) = d;
        if dx.abs() <= dy.abs() {
            if dy < 0.0 { TipEdge::Top } else { TipEdge::Bottom }
        } else if dx < 0.0 {
            TipEdge::Left
        } else {
            TipEdge::Right
        }
    }

    /// 1 px strips zeroed on the three edges away from the tip: (top, right, bottom, left).
    fn margins(self) -> (i32, i32, i32, i32) {
        match self {
            TipEdge::Bottom => (1, 1, 0, 1),
            TipEdge::Top => (0, 1, 1, 1),
            TipEdge::Right => (1, 0, 1, 1),
            TipEdge::Left => (1, 1, 1, 0),
        }
    }
}

/// One camera's calibration and the thresholds derived from it.
pub struct Camera {
    pub h: Homography,
    /// Added to a pixel index to get the homography's image coordinate
    /// (0.5 when the calibration puts pixel centres at +0.5).
    pub pixel_offset: f64,
    pub tip_dir: (f64, f64),
    pub board_px: f64,
    watch_roi: Rect,
    watch_mask: Mat,
    width: i32,
    height: i32,
    hough_threshold: i32,
    min_new_pixels: i32,
    min_contour_area: f64,
}

/// How far out from the centre a camera looks for darts, in board units (1 = the outer double
/// wire): past the board, so a dart in the surround is a miss rather than nothing, and a dart's
/// flight beyond the board still shapes its line. 1.6 to 2.0 bench the same on the vision dataset.
const WATCH_RADIUS: f64 = 1.7;

fn ring_points(r: f64, n: usize) -> impl Iterator<Item = BoardPoint> {
    (0..n).map(move |k| {
        let t = std::f64::consts::TAU * k as f64 / n as f64;
        BoardPoint { x: r * t.cos(), y: r * t.sin() }
    })
}

impl Camera {
    pub fn new(h: Homography, pixel_offset: f64, width: i32, height: i32) -> Result<Camera> {
        let px = |b: BoardPoint| {
            let p = h.to_image(b);
            (p.x - pixel_offset, p.y - pixel_offset)
        };
        let span = |r: f64| {
            let ring: Vec<(f64, f64)> = ring_points(r, 20).map(px).collect();
            let (ymin, ymax) = ring.iter().fold((f64::MAX, f64::MIN), |(a, b), p| (a.min(p.1), b.max(p.1)));
            let (xmin, xmax) = ring.iter().fold((f64::MAX, f64::MIN), |(a, b), p| (a.min(p.0), b.max(p.0)));
            (xmin, xmax, ymin, ymax)
        };
        let board_px = {
            let (_, _, ymin, ymax) = span(1.0);
            ymax - ymin
        };
        let (xmin, xmax, ymin, ymax) = span(WATCH_RADIUS);
        let frame = Rect::new(0, 0, width, height);
        let watch_roi = rect_and(
            Rect::new(xmin.floor() as i32, ymin.floor() as i32, (xmax - xmin).ceil() as i32 + 1, (ymax - ymin).ceil() as i32 + 1),
            frame,
        );

        let mut watch_mask = Mat::zeros(height, width, core::CV_8UC1)?.to_mat()?;
        let outline: Vector<Point> =
            ring_points(WATCH_RADIUS, 72).map(px).map(|(x, y)| Point::new(x.round() as i32, y.round() as i32)).collect();
        let polys: Vector<Vector<Point>> = std::iter::once(outline).collect();
        imgproc::fill_poly_def(&mut watch_mask, &polys, Scalar::all(255.0))?;

        let tip_dir = estimate_tip_dir(&px, width, height)?;
        // Integer thresholds truncate toward zero; the contour area does not.
        let s = board_px / 400.0;
        Ok(Camera {
            h,
            pixel_offset,
            tip_dir,
            board_px,
            watch_roi,
            watch_mask,
            width,
            height,
            hough_threshold: (s * 16.0) as i32,
            min_new_pixels: (s * 160.0) as i32,
            min_contour_area: s * 32.0,
        })
    }

    fn to_board(&self, x: f64, y: f64) -> BoardPoint {
        self.h.to_board(ImagePoint { x: x + self.pixel_offset, y: y + self.pixel_offset })
    }
}

/// The camera's pose from solvePnP on the double ring with f = min(w, h); the tip
/// points opposite to the image of the board normal that faces the camera.
fn estimate_tip_dir(px: &dyn Fn(BoardPoint) -> (f64, f64), w: i32, h: i32) -> Result<(f64, f64)> {
    let mut obj: Vector<Point3f> = Vector::new();
    let mut img: Vector<Point2f> = Vector::new();
    for b in ring_points(1.0, 20).chain(std::iter::once(BoardPoint { x: 0.0, y: 0.0 })) {
        obj.push(Point3f::new((170.0 * b.x) as f32, (170.0 * b.y) as f32, 0.0));
        let (x, y) = px(b);
        img.push(Point2f::new(x as f32, y as f32));
    }
    let f = w.min(h) as f64;
    let k = Mat::from_slice_2d(&[[f, 0.0, w as f64 / 2.0], [0.0, f, h as f64 / 2.0], [0.0, 0.0, 1.0]])?;
    let dist = Mat::default();
    let (mut rvec, mut tvec) = (Mat::default(), Mat::default());
    if !calib3d::solve_pnp_def(&obj, &img, &k, &dist, &mut rvec, &mut tvec)? {
        return Ok((0.0, 1.0));
    }
    let mut r = Mat::default();
    calib3d::rodrigues_def(&rvec, &mut r)?;
    let (r, t) = (|i, j| *r.at_2d::<f64>(i, j).unwrap(), |i| *tvec.at::<f64>(i).unwrap());
    // camera centre C = -R^T t; only its z sign matters here
    let cz = -(r(0, 2) * t(0) + r(1, 2) * t(1) + r(2, 2) * t(2));
    let z = if cz >= 0.0 { 50.0 } else { -50.0 };
    let probe: Vector<Point3f> = Vector::from_iter([Point3f::new(0.0, 0.0, 0.0), Point3f::new(0.0, 0.0, z)]);
    let mut out: Vector<Point2f> = Vector::new();
    calib3d::project_points_def(&probe, &rvec, &tvec, &k, &dist, &mut out)?;
    let (p0, p1) = (out.get(0)?, out.get(1)?);
    let (vx, vy) = ((p1.x - p0.x) as f64, (p1.y - p0.y) as f64);
    let n = vx.hypot(vy);
    Ok(if n > 0.001 { (-vx / n, -vy / n) } else { (0.0, 1.0) })
}

fn rect_and(a: Rect, b: Rect) -> Rect {
    let x0 = a.x.max(b.x);
    let y0 = a.y.max(b.y);
    let x1 = (a.x + a.width).min(b.x + b.width);
    let y1 = (a.y + a.height).min(b.y + b.height);
    Rect::new(x0, y0, (x1 - x0).max(0), (y1 - y0).max(0))
}

fn crop(m: &Mat, r: Rect) -> Result<Mat> {
    m.roi(r)?.try_clone()
}

/// The bounding box of the non-zero pixels, at least 1 x 1. `None` when empty.
fn find_roi(mask: &Mat) -> Result<Option<Rect>> {
    let mut pts: Vector<Point> = Vector::new();
    core::find_non_zero(mask, &mut pts)?;
    if pts.is_empty() {
        return Ok(None);
    }
    let r = imgproc::bounding_rect(&pts)?;
    Ok(Some(Rect::new(r.x, r.y, r.width.max(1), r.height.max(1))))
}

/// The changed pixels: absdiff, zero the margin strips, median blur, threshold, then
/// drop contours smaller than `min_area`. Inputs are 8-bit gray.
fn frame_diff(a: &Mat, b: &Mat, kernel: i32, threshold: f64, edge: TipEdge, min_area: f64) -> Result<Mat> {
    let mut d = Mat::default();
    core::absdiff(a, b, &mut d)?;
    let (top, right, bottom, left) = edge.margins();
    let (w, h) = (d.cols(), d.rows());
    for strip in [
        Rect::new(0, 0, w, top.min(h)),
        Rect::new(w - right.min(w), 0, right.min(w), h),
        Rect::new(0, h - bottom.min(h), w, bottom.min(h)),
        Rect::new(0, 0, left.min(w), h),
    ] {
        if strip.area() > 0 {
            d.roi_mut(strip)?.set_to_def(&Scalar::all(0.0))?;
        }
    }
    let mut blurred = Mat::default();
    if kernel > 1 {
        imgproc::median_blur(&d, &mut blurred, kernel)?;
    } else {
        blurred = d;
    }
    let mut bin = Mat::default();
    imgproc::threshold(&blurred, &mut bin, threshold, 255.0, imgproc::THRESH_BINARY)?;
    if min_area > 0.0 {
        let mut contours: Vector<Vector<Point>> = Vector::new();
        imgproc::find_contours_def(&bin, &mut contours, imgproc::RETR_EXTERNAL, imgproc::CHAIN_APPROX_SIMPLE)?;
        let small: Vector<Vector<Point>> =
            contours.into_iter().filter(|c| imgproc::contour_area_def(c).is_ok_and(|a| a < min_area)).collect();
        if !small.is_empty() {
            imgproc::draw_contours(&mut bin, &small, -1, Scalar::all(0.0), imgproc::FILLED, imgproc::LINE_8, &core::no_array(), i32::MAX, Point::default())?;
        }
    }
    Ok(bin)
}

/// The tip: the mean of the pixels whose projection on `d` is within 1 of the maximum.
fn tip_point(mask: &Mat, d: (f64, f64)) -> Result<Option<(f64, f64)>> {
    let mut pts: Vector<Point> = Vector::new();
    core::find_non_zero(mask, &mut pts)?;
    let proj = |p: &Point| d.0 * p.x as f64 + d.1 * p.y as f64;
    let Some(max) = pts.iter().map(|p| proj(&p)).reduce(f64::max) else { return Ok(None) };
    let (mut sx, mut sy, mut n) = (0.0, 0.0, 0.0);
    for p in pts.iter().filter(|p| proj(p) >= max - 1.0) {
        sx += p.x as f64;
        sy += p.y as f64;
        n += 1.0;
    }
    Ok(Some((sx / n, sy / n)))
}

/// Morphological skeleton with a 3x3 rect kernel.
fn skeletonize(mask: &Mat) -> Result<Mat> {
    let k = imgproc::get_structuring_element_def(imgproc::MORPH_RECT, Size::new(3, 3))?;
    let mut img = mask.try_clone()?;
    let mut skel = Mat::zeros(mask.rows(), mask.cols(), core::CV_8UC1)?.to_mat()?;
    while core::count_non_zero(&img)? > 0 {
        let (mut eroded, mut opened, mut diff, mut next) = (Mat::default(), Mat::default(), Mat::default(), Mat::default());
        imgproc::erode_def(&img, &mut eroded, &k)?;
        imgproc::dilate_def(&eroded, &mut opened, &k)?;
        core::subtract_def(&img, &opened, &mut diff)?;
        core::bitwise_or_def(&skel, &diff, &mut next)?;
        skel = next;
        img = eroded;
    }
    Ok(skel)
}

/// The line rho = x cos t + y sin t clipped to a w x h box,
/// endpoints ordered by y.
fn line_from_hough(rho: f64, theta: f64, w: f64, h: f64) -> Option<((f64, f64), (f64, f64))> {
    let (c, s) = (theta.cos(), theta.sin());
    let mut pts: Vec<(f64, f64)> = Vec::new();
    let mut push = |p: (f64, f64)| {
        let inside = p.0 >= -1e-9 && p.0 <= w + 1e-9 && p.1 >= -1e-9 && p.1 <= h + 1e-9;
        if inside && !pts.iter().any(|q| (q.0 - p.0).abs() < 1e-6 && (q.1 - p.1).abs() < 1e-6) {
            pts.push(p);
        }
    };
    if s.abs() > 1e-12 {
        push((0.0, rho / s));
        push((w, (rho - w * c) / s));
    }
    if c.abs() > 1e-12 {
        push((rho / c, 0.0));
        push(((rho - h * s) / c, h));
    }
    if pts.len() < 2 {
        return None;
    }
    let (a, b) = (pts[0], pts[1]);
    Some(if a.1 <= b.1 { (a, b) } else { (b, a) })
}

/// The perpendicular distance from p to the line through a and b.
pub fn distance_to(p: BoardPoint, a: BoardPoint, b: BoardPoint) -> f64 {
    let (dx, dy) = (b.x - a.x, b.y - a.y);
    let l = dx.hypot(dy);
    if l < 1e-10 {
        return (p.x - a.x).hypot(p.y - a.y);
    }
    (dy * p.x - dx * p.y + b.x * a.y - b.y * a.x).abs() / l
}

/// One camera's reading of a throw.
#[derive(Debug, Clone, Default)]
pub struct Read {
    /// Too few added pixels against removed ones: the change wasn't a dart landing.
    pub reject: bool,
    pub tip_px: Option<(f64, f64)>,
    pub board: Option<BoardPoint>,
    pub line: Option<(BoardPoint, BoardPoint)>,
    /// Election sort key: distance from the tip to the camera's own dart axis.
    pub key: f64,
    pub added_px: i32,
    pub removed_px: i32,
}

impl Camera {
    /// Where the board changed, padded toward the tip.
    /// `None` when nothing changed on the board.
    pub fn dart_rect(&self, before: &Mat, after: &Mat, p: &Params) -> Result<Option<Rect>> {
        let s = p.motion_scale;
        let small = Size::new(self.width / s, self.height / s);
        let (mut a, mut b) = (Mat::default(), Mat::default());
        imgproc::resize(before, &mut a, small, 0.0, 0.0, imgproc::INTER_LINEAR)?;
        imgproc::resize(after, &mut b, small, 0.0, 0.0, imgproc::INTER_LINEAR)?;
        let roi = Rect::new(self.watch_roi.x / s, self.watch_roi.y / s, self.watch_roi.width / s, self.watch_roi.height / s);
        let roi = rect_and(roi, Rect::new(0, 0, small.width, small.height));
        let mask = frame_diff(&crop(&a, roi)?, &crop(&b, roi)?, p.motion_kernel, p.motion_threshold, TipEdge::Bottom, 0.0)?;
        let Some(r) = find_roi(&mask)? else { return Ok(None) };
        let r = Rect::new((r.x + roi.x) * s, (r.y + roi.y) * s, r.width * s, r.height * s);

        let (big, small) = (self.height as f64 / 10.0, self.height as f64 / 20.0);
        let (mut l, mut t, mut rt, mut bt) = (small, small, small, small);
        match TipEdge::of(self.tip_dir) {
            TipEdge::Bottom => bt = big,
            TipEdge::Top => t = big,
            TipEdge::Right => rt = big,
            TipEdge::Left => l = big,
        }
        let x0 = (r.x as f64 - l).max(0.0) as i32;
        let y0 = (r.y as f64 - t).max(0.0) as i32;
        let x1 = ((r.x + r.width) as f64 + rt).min(self.width as f64) as i32;
        let y1 = ((r.y + r.height) as f64 + bt).min(self.height as f64) as i32;
        Ok(Some(Rect::new(x0, y0, x1 - x0, y1 - y0)))
    }

    /// The dart from three frames: P the empty board at the visit's start, R before this dart, F after it.
    pub fn detect(&self, p_frame: &Mat, r_frame: &Mat, f_frame: &Mat, rect: Rect, p: &Params) -> Result<Read> {
        let edge = TipEdge::of(self.tip_dir);
        let diff = |a: &Mat, b: &Mat| frame_diff(a, b, p.detection_kernel, p.detection_threshold, edge, self.min_contour_area);
        let mut read = Read { key: 1e9, ..Read::default() };

        let new_full = diff(&crop(r_frame, rect)?, &crop(f_frame, rect)?)?;
        let Some(roi) = find_roi(&new_full)? else {
            read.reject = true;
            return Ok(read);
        };
        let abs = Rect::new(rect.x + roi.x, rect.y + roi.y, roi.width, roi.height);
        let new = crop(&new_full, roi)?;
        let old = diff(&crop(p_frame, abs)?, &crop(r_frame, abs)?)?;
        let all = diff(&crop(p_frame, abs)?, &crop(f_frame, abs)?)?;
        let watched = crop(&self.watch_mask, abs)?;

        let and = |a: &Mat, b: &Mat| -> Result<Mat> {
            let mut o = Mat::default();
            core::bitwise_and_def(a, b, &mut o)?;
            Ok(o)
        };
        let not = |a: &Mat| -> Result<Mat> {
            let mut o = Mat::default();
            core::bitwise_not_def(a, &mut o)?;
            Ok(o)
        };
        let vanished = and(&old, &not(&all)?)?;
        let m_new = and(&new, &not(&old)?)?;
        let overlap = and(&and(&new, &old)?, &all)?;
        read.removed_px = core::count_non_zero(&and(&vanished, &watched)?)?;
        read.added_px = core::count_non_zero(&and(&m_new, &watched)?)?;

        let d = self.tip_dir;
        let dot = |t: (f64, f64)| d.0 * t.0 + d.1 * t.1;
        let mask = match (tip_point(&m_new, d)?, tip_point(&overlap, d)?) {
            (Some(t1), Some(t2)) if dot(t2) > dot(t1) => m_new,
            _ => {
                let mut o = Mat::default();
                core::bitwise_or_def(&m_new, &overlap, &mut o)?;
                o
            }
        };

        let skel = skeletonize(&mask)?;
        let mut lines: Vector<Vec2f> = Vector::new();
        imgproc::hough_lines(&skel, &mut lines, 1.0, std::f64::consts::PI / 180.0, self.hough_threshold, 0.0, 0.0, 0.0, std::f64::consts::PI, false)?;
        let (ox, oy) = (abs.x as f64, abs.y as f64);
        if let Some(l) = lines.iter().next() {
            if let Some((a, b)) = line_from_hough(l[0] as f64, l[1] as f64, abs.width as f64, abs.height as f64) {
                read.line = Some((self.to_board(a.0 + ox, a.1 + oy), self.to_board(b.0 + ox, b.1 + oy)));
            }
        }

        if let Some((x, y)) = tip_point(&mask, d)? {
            let tip = (x + ox, y + oy);
            let board_tip = self.to_board(tip.0, tip.1);
            read.tip_px = Some(tip);
            read.board = Some(board_tip);
            if let Some((a, b)) = read.line {
                read.key = distance_to(board_tip, a, b);
            }
        }

        let total = read.removed_px + read.added_px;
        read.reject = total < self.min_new_pixels || total == 0 || (read.added_px as f64 / total as f64) < p.min_new_ratio;
        Ok(read)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn tip_edge_follows_the_dominant_axis() {
        assert_eq!(TipEdge::of((0.0, 1.0)), TipEdge::Bottom);
        assert_eq!(TipEdge::of((0.2, -0.9)), TipEdge::Top);
        assert_eq!(TipEdge::of((0.9, 0.2)), TipEdge::Right);
        assert_eq!(TipEdge::of((-0.9, 0.2)), TipEdge::Left);
    }

    #[test]
    fn hough_line_is_clipped_and_ordered_by_y() {
        // vertical line x = 5 in a 10 x 20 box
        let (a, b) = line_from_hough(5.0, 0.0, 10.0, 20.0).unwrap();
        assert_eq!((a, b), ((5.0, 0.0), (5.0, 20.0)));
    }

    #[test]
    fn tip_point_takes_the_farthest_pixels_along_d() {
        let mut m = Mat::zeros(10, 10, core::CV_8UC1).unwrap().to_mat().unwrap();
        for y in 2..=7 {
            *m.at_2d_mut::<u8>(y, 4).unwrap() = 255;
        }
        assert_eq!(tip_point(&m, (0.0, 1.0)).unwrap(), Some((4.0, 6.5))); // keeps p >= max - 1: rows 6 and 7
        assert_eq!(tip_point(&m, (0.0, -1.0)).unwrap(), Some((4.0, 2.5)));
    }

    #[test]
    fn distance_to_a_line() {
        let a = BoardPoint { x: 0.0, y: 0.0 };
        let b = BoardPoint { x: 1.0, y: 0.0 };
        assert!((distance_to(BoardPoint { x: 0.5, y: 0.25 }, a, b) - 0.25).abs() < 1e-12);
    }
}
