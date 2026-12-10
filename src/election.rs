//! Electing one tip from every camera's line and tip.

use crate::detect::Read;
use crate::geometry::BoardPoint;
use crate::scoring::{segment_at, Rings, Segment};

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Agreement {
    /// every other camera's line crosses this camera's in its own segment
    All,
    /// some do
    Some,
    /// none do: one camera's own tip
    One,
}

#[derive(Debug, Clone)]
pub struct Throw {
    pub point: BoardPoint,
    pub segment: Segment,
    pub agreement: Agreement,
}

/// Where two lines cross; parallel lines are nudged apart rather than divided by zero.
fn intersect(a1: BoardPoint, a2: BoardPoint, b1: BoardPoint, b2: BoardPoint) -> BoardPoint {
    let (rx, ry) = (a2.x - a1.x, a2.y - a1.y);
    let (sx, sy) = (b2.x - b1.x, b2.y - b1.y);
    let mut d = rx * sy - ry * sx;
    if d.abs() < 1e-10 {
        d += 1e-6;
    }
    let t = ((b1.x - a1.x) * sy - (b1.y - a1.y) * sx) / d;
    BoardPoint { x: a1.x + t * rx, y: a1.y + t * ry }
}

fn dist(a: BoardPoint, b: BoardPoint) -> f64 {
    (a.x - b.x).hypot(a.y - b.y)
}

/// Elect the throw from every camera's read. `None` when no camera has a tip.
pub fn elect(reads: &[Read], rings: &Rings) -> Option<Throw> {
    // (camera, intersection point, its segment, distance from that camera's own point)
    let mut hits: Vec<(usize, BoardPoint, Segment, f64)> = Vec::new();
    for i in 0..reads.len() {
        for j in i + 1..reads.len() {
            let (Some((a1, a2)), Some((b1, b2))) = (reads[i].line, reads[j].line) else { continue };
            let x = intersect(a1, a2, b1, b2);
            let seg = segment_at(x, rings);
            for k in [i, j] {
                let d = reads[k].board.map_or(1e9, |own| dist(own, x));
                hits.push((k, x, seg.clone(), d));
            }
        }
    }

    let mut order: Vec<usize> = (0..reads.len()).filter(|&i| reads[i].board.is_some()).collect();
    order.sort_by(|&a, &b| reads[a].key.total_cmp(&reads[b].key));

    for &i in &order {
        let own = segment_at(reads[i].board.unwrap(), rings).name;
        let mut mine: Vec<&(usize, BoardPoint, Segment, f64)> = hits.iter().filter(|h| h.0 == i).collect();
        mine.sort_by(|a, b| a.3.total_cmp(&b.3));
        if mine.is_empty() {
            continue;
        }
        if mine.iter().all(|h| h.2.name == own) {
            return Some(Throw { point: mine[0].1, segment: mine[0].2.clone(), agreement: Agreement::All });
        }
        if let Some(h) = mine.iter().find(|h| h.2.name == own) {
            return Some(Throw { point: h.1, segment: h.2.clone(), agreement: Agreement::Some });
        }
    }
    let first = *order.first()?;
    let point = reads[first].board.unwrap();
    Some(Throw { point, segment: segment_at(point, rings), agreement: Agreement::One })
}

#[cfg(test)]
mod tests {
    use super::*;

    fn read(own: (f64, f64), line: ((f64, f64), (f64, f64)), key: f64) -> Read {
        let p = |(x, y): (f64, f64)| BoardPoint { x, y };
        Read { board: Some(p(own)), line: Some((p(line.0), p(line.1))), key, ..Read::default() }
    }

    #[test]
    fn two_agreeing_lines_meet_at_the_tip() {
        // lines x = 0 and y = 0.3 cross at (0, 0.3), inside S20
        let reads = [
            read((0.01, 0.3), ((0.0, -1.0), (0.0, 1.0)), 0.01),
            read((0.0, 0.31), ((-1.0, 0.3), (1.0, 0.3)), 0.01),
        ];
        let t = elect(&reads, &Rings::REGULATION).unwrap();
        assert_eq!(t.agreement, Agreement::All);
        assert_eq!(t.segment.name, "S20");
        assert!(dist(t.point, BoardPoint { x: 0.0, y: 0.3 }) < 1e-9);
    }

    #[test]
    fn no_line_falls_back_to_the_best_cameras_own_point() {
        let mut a = read((0.0, 0.6), ((0.0, 0.0), (0.0, 1.0)), 0.5);
        a.line = None;
        let t = elect(&[a], &Rings::REGULATION).unwrap();
        assert_eq!((t.agreement, t.segment.name.as_str()), (Agreement::One, "T20"));
    }
}
