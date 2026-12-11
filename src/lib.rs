//! Dart detection for dartcade: from calibrated camera frames to where a dart landed.

pub mod calibrate;
pub mod detect;
pub mod election;
pub mod geometry;
pub mod scoring;

use detect::{Camera, Params, Read};
use election::Throw;
use opencv::core::Mat;
use scoring::Rings;

/// What one throw produced.
#[derive(Debug, Clone)]
pub enum Outcome {
    Dart(Throw),
    /// The board changed but no camera saw a dart land (a bounce-out, or a dart knocked or moved).
    Bounce,
    /// No camera saw a change or a tip.
    Nothing,
}

pub struct Board {
    pub cameras: Vec<Camera>,
    pub params: Params,
    pub rings: Rings,
}

impl Board {
    /// One thread per camera, then the election.
    /// Frames are per camera: `turn_start` (P), `before` (R) and `after` (F), 8-bit gray.
    ///
    /// Call `opencv::core::set_num_threads(1)` once at start-up: OpenCV's OpenMP pool nested
    /// under these camera threads oversubscribes the CPU (worst dart 33 ms against 6 ms here).
    pub fn detect(&self, turn_start: &[Mat], before: &[Mat], after: &[Mat]) -> detect::Result<(Outcome, Vec<Read>)> {
        let reads: Vec<detect::Result<Read>> = std::thread::scope(|s| {
            let jobs: Vec<_> = self
                .cameras
                .iter()
                .enumerate()
                .map(|(i, cam)| {
                    s.spawn(move || -> detect::Result<Read> {
                        match cam.dart_rect(&before[i], &after[i], &self.params)? {
                            Some(rect) => cam.detect(&turn_start[i], &before[i], &after[i], rect, &self.params),
                            None => Ok(Read { reject: true, key: 1e9, ..Read::default() }),
                        }
                    })
                })
                .collect();
            jobs.into_iter().map(|j| j.join().expect("camera thread panicked")).collect()
        });
        let reads = reads.into_iter().collect::<detect::Result<Vec<Read>>>()?;
        if reads.iter().all(|r| r.reject) {
            let saw_anything = reads.iter().any(|r| r.added_px + r.removed_px > 0);
            return Ok((if saw_anything { Outcome::Bounce } else { Outcome::Nothing }, reads));
        }
        let outcome = election::elect(&reads, &self.rings).map_or(Outcome::Nothing, Outcome::Dart);
        Ok((outcome, reads))
    }
}
