//! Where a point lands on the board, as dartcade scores it (backend/src/shared/board.ts).
//!
//! Board frame: normalised, bull at the origin, y up, r = 1 at the outer double wire.

use crate::geometry::BoardPoint;

/// Ring wire radii in board units, outward from the bull.
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct Rings {
    pub bull50: f64,
    pub bull25: f64,
    /// inner single -> treble
    pub treble_inner: f64,
    /// treble -> outer single
    pub treble_outer: f64,
    /// outer single -> double
    pub double_inner: f64,
}

impl Rings {
    /// Dartcade's regulation wires (backend/src/shared/board.ts).
    pub const REGULATION: Rings =
        Rings { bull50: 0.037, bull25: 0.094, treble_inner: 0.582, treble_outer: 0.629, double_inner: 0.953 };

    /// From dartcade's rings JSON (`bull50`, `bull25`, `single`, `treble`, `outer`), regulation for a missing key.
    pub fn from_dartcade(v: &serde_json::Value) -> Rings {
        let f = |k: &str, d: f64| v[k].as_f64().unwrap_or(d);
        let r = Rings::REGULATION;
        Rings {
            bull50: f("bull50", r.bull50),
            bull25: f("bull25", r.bull25),
            treble_inner: f("single", r.treble_inner),
            treble_outer: f("treble", r.treble_outer),
            double_inner: f("outer", r.double_inner),
        }
    }

    /// As dartcade's rings JSON, the inverse of `from_dartcade`.
    pub fn to_dartcade(&self) -> serde_json::Value {
        serde_json::json!({"bull50": self.bull50, "bull25": self.bull25, "single": self.treble_inner, "treble": self.treble_outer, "outer": self.double_inner})
    }
}

/// The numbers from 3 o'clock, clockwise.
const SECTORS: [u8; 20] = [6, 10, 15, 2, 17, 3, 19, 7, 16, 8, 11, 14, 9, 12, 5, 20, 1, 18, 4, 13];

pub fn number_at(p: BoardPoint) -> u8 {
    let a = (-p.y.atan2(p.x).to_degrees() + 360.0).rem_euclid(360.0);
    SECTORS[(((a + 9.0) / 18.0).floor() as usize) % 20]
}

/// The bed a dart is in, as dartcade's `Bed`.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Bed {
    Outside,
    Single,
    SingleInner,
    SingleOuter,
    Triple,
    Double,
}

/// A scored segment, as dartcade's `Segment`: Bull (50), 25, S20, T20, D20, or M20 for a miss
/// next to the 20.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Segment {
    pub name: String,
    pub number: u8,
    pub bed: Bed,
    pub multiplier: u8,
}

pub fn segment_at(p: BoardPoint, rings: &Rings) -> Segment {
    let r = p.x.hypot(p.y);
    let n = number_at(p);
    let (name, number, bed, multiplier) = if r <= rings.bull50 {
        ("Bull".into(), 50, Bed::Double, 1)
    } else if r <= rings.bull25 {
        ("25".into(), 25, Bed::Single, 1)
    } else if r > 1.0 {
        (format!("M{n}"), n, Bed::Outside, 0)
    } else if r > rings.double_inner {
        (format!("D{n}"), n, Bed::Double, 2)
    } else if r > rings.treble_outer {
        (format!("S{n}"), n, Bed::SingleOuter, 1)
    } else if r > rings.treble_inner {
        (format!("T{n}"), n, Bed::Triple, 3)
    } else {
        (format!("S{n}"), n, Bed::SingleInner, 1)
    };
    Segment { name, number, bed, multiplier }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn name(x: f64, y: f64) -> String {
        segment_at(BoardPoint { x, y }, &Rings::REGULATION).name
    }

    #[test]
    fn compass_points() {
        assert_eq!(name(0.0, 0.3), "S20");
        assert_eq!(name(0.3, 0.0), "S6");
        assert_eq!(name(0.0, -0.3), "S3");
        assert_eq!(name(-0.3, 0.0), "S11");
    }

    #[test]
    fn beds_by_radius() {
        assert_eq!(name(0.0, 0.0), "Bull");
        assert_eq!(name(0.07, 0.0), "25");
        assert_eq!(name(0.0, 0.6), "T20");
        assert_eq!(name(0.0, 0.8), "S20");
        assert_eq!(name(0.0, 0.97), "D20");
        assert_eq!(name(0.0, 1.2), "M20");
    }

    #[test]
    fn beds_and_multipliers() {
        let at = |y| segment_at(BoardPoint { x: 0.0, y }, &Rings::REGULATION);
        assert_eq!((at(0.0).number, at(0.0).bed, at(0.0).multiplier), (50, Bed::Double, 1));
        assert_eq!((at(0.3).bed, at(0.6).bed, at(0.8).bed), (Bed::SingleInner, Bed::Triple, Bed::SingleOuter));
        assert_eq!((at(0.6).multiplier, at(0.97).multiplier, at(1.2).multiplier), (3, 2, 0));
    }

    #[test]
    fn sector_boundary_is_nine_degrees_off_the_axis() {
        let just_inside = 8.9f64.to_radians();
        let just_past = 9.1f64.to_radians();
        // clockwise from the top: 20 then 1
        assert_eq!(name(0.3 * just_inside.sin(), 0.3 * just_inside.cos()), "S20");
        assert_eq!(name(0.3 * just_past.sin(), 0.3 * just_past.cos()), "S1");
    }
}
