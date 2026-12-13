//! The detector as a long-running child process of dartcade's bridge, which keeps its own frames
//! and motion tracking (see go/detect).
//!
//!   dartcade-vision
//!
//! Protocol version 1. Points are in board units (bull at the origin, y up, r = 1 at the outer
//! double wire) or image pixels, as {"x": .., "y": ..}.
//!
//! stdin, first line: the calibration as JSON,
//!   {"v": 1,
//!    "cameras": [{"homography": [9 numbers, board -> image, row-major], "width": W, "height": H}, ...],
//!    "rings": {"bull50": .., "bull25": .., "single": .., "treble": .., "outer": ..}}
//! Pixel centres sit at +0.5, as in dartcade's calibration. A missing ring is the regulation one.
//! stdout answers {"v": 1, "ready": true}, or {"error": "..."} and the process exits.
//!
//! Then one request per dart, raw bytes with no header: every camera's 8-bit gray frame (W*H bytes,
//! rows top to bottom) of the empty board at the visit's start, then of the board before the dart,
//! then after it. Each request gets one JSON line:
//!   {"result": "dart" | "bounce" | "none",
//!    "tip": {..}, "segment": {"name": "T20", "number": 20, "bed": "Triple", "multiplier": 3},
//!    "agreement": "all" | "some" | "one",
//!    "cameras": [{"saw": "dart" | "change" | "nothing", "tip": {..} | null, "tip_px": {..} | null,
//!                 "added_px": n, "removed_px": n}, ...]}
//! tip, segment and agreement only for a dart; segment as dartcade's Segment. agreement is how many
//! cameras' lines meet in the segment: all, some, or none (one camera's own tip). A camera "saw" a
//! dart land, some other change (a dart knocked or pulled), or nothing. A failed request answers
//! {"error": "..."} and the next one is read. EOF on stdin ends the process.
//!
//!   dartcade-vision calibrate
//!
//! Calibrates once and exits. stdin, first line:
//!   {"v": 1, "cameras": [{"width": W, "height": H, and one of
//!                         "twenty": {..}            a click on the 20's bed: the board found from it,
//!                         "clicks": [5 points]      clicks on the points `calibrate::click_points` names,
//!                         "previous": [9 numbers]   an earlier calibration of the camera, which may have moved
//!                                                   since: the board found with the 20 where that had it,
//!                         "homography": [9 numbers] a calibration within a few pixels, fitted to the board's edges
//!                        }, ...],
//!    "rings": {..}, "fit_rings": true | false}
//! then every camera's 8-bit gray frame of the empty board, as above. With fit_rings the board's
//! rings are measured from every camera too, and each camera fitted to them.
//! stdout, one line:
//!   {"cameras": [{"homography": [..], "points": n, "error_px": .., "error_mm": ..} | {"error": "..."}, ...],
//!    "rings": {..}}
//! points is how many of the board's edges the fit rests on (0 for clicks). rings is what was
//! measured, or what was sent. A request that can't be read, or rings that can't be fitted, answer
//! {"error": "..."}.

use dartcade_vision::calibrate::{self, Fit, Gray};
use dartcade_vision::detect::{Camera, Params, Read};
use dartcade_vision::election::Agreement;
use dartcade_vision::geometry::{BoardPoint, Homography, ImagePoint};
use dartcade_vision::scoring::Rings;
use dartcade_vision::{Board, Outcome};
use opencv::core::Mat;
use opencv::prelude::*;
use serde_json::{json, Value};
use std::io::{BufRead, Read as _, Write};

const VERSION: i64 = 1;

fn board_of(config: &Value) -> Result<(Board, Vec<(i32, i32)>), String> {
    if config["v"].as_i64() != Some(VERSION) {
        return Err(format!("config: protocol version {} wanted, got {}", VERSION, config["v"]));
    }
    let cams = config["cameras"].as_array().filter(|c| !c.is_empty()).ok_or("config: no cameras")?;
    let mut cameras = Vec::new();
    let mut sizes = Vec::new();
    for (i, c) in cams.iter().enumerate() {
        let v: Vec<f64> = c["homography"].as_array().map_or(vec![], |a| a.iter().filter_map(Value::as_f64).collect());
        let (w, h) = (c["width"].as_i64().unwrap_or(0) as i32, c["height"].as_i64().unwrap_or(0) as i32);
        if v.len() != 9 || w <= 0 || h <= 0 {
            return Err(format!("config: camera {i} needs a 9-number homography, width and height"));
        }
        let m = [[v[0], v[1], v[2]], [v[3], v[4], v[5]], [v[6], v[7], v[8]]];
        let hom = Homography::from_board_to_image(m).ok_or(format!("config: camera {i} homography is singular"))?;
        cameras.push(Camera::new(hom, 0.5, w, h).map_err(|e| format!("config: camera {i}: {e}"))?);
        sizes.push((w, h));
    }
    let rings = Rings::from_dartcade(&config["rings"]);
    Ok((Board { cameras, params: Params::default(), rings }, sizes))
}

fn pt(p: Option<BoardPoint>) -> Value {
    p.map_or(Value::Null, |p| json!({"x": p.x, "y": p.y}))
}

fn camera(r: &Read) -> Value {
    let saw = if !r.reject {
        "dart"
    } else if r.added_px + r.removed_px > 0 {
        "change"
    } else {
        "nothing"
    };
    json!({"saw": saw, "tip": pt(r.board), "tip_px": pt(r.tip_px.map(|(x, y)| BoardPoint { x, y })),
           "added_px": r.added_px, "removed_px": r.removed_px})
}

fn answer(board: &Board, frames: &[Mat]) -> Value {
    let n = board.cameras.len();
    let (outcome, reads) = match board.detect(&frames[..n], &frames[n..2 * n], &frames[2 * n..]) {
        Ok(r) => r,
        Err(e) => return json!({"error": e.to_string()}),
    };
    let cameras: Vec<Value> = reads.iter().map(camera).collect();
    match outcome {
        Outcome::Dart(t) => {
            let s = &t.segment;
            let agreement = match t.agreement {
                Agreement::All => "all",
                Agreement::Some => "some",
                Agreement::One => "one",
            };
            json!({"result": "dart", "tip": pt(Some(t.point)),
                   "segment": {"name": s.name, "number": s.number, "bed": format!("{:?}", s.bed), "multiplier": s.multiplier},
                   "agreement": agreement, "cameras": cameras})
        }
        Outcome::Bounce => json!({"result": "bounce", "cameras": cameras}),
        Outcome::Nothing => json!({"result": "none", "cameras": cameras}),
    }
}

fn fit_json(f: Result<Fit, String>) -> Value {
    match f {
        Ok(f) => json!({"homography": f.homography, "points": f.points, "error_px": f.error_px, "error_mm": f.error_mm}),
        Err(e) => json!({"error": e}),
    }
}

/// Nine numbers as a homography (one that isn't a number is NaN, which nothing fits to).
fn homography(v: &Value) -> Option<[f64; 9]> {
    let h = v.as_array().filter(|h| h.len() == 9)?;
    Some(std::array::from_fn(|i| h[i].as_f64().unwrap_or(f64::NAN)))
}

/// The answer to a `calibrate` request: its first line, then the frames read from input.
fn calibration(line: &str, input: &mut impl std::io::Read) -> Result<Value, String> {
    let req: Value = serde_json::from_str(line).map_err(|e| format!("request: {e}"))?;
    if req["v"].as_i64() != Some(VERSION) {
        return Err(format!("request: protocol version {} wanted, got {}", VERSION, req["v"]));
    }
    let cams = req["cameras"].as_array().filter(|c| !c.is_empty()).ok_or("request: no cameras")?;
    let point = |v: &Value| Some(ImagePoint::new(v["x"].as_f64()?, v["y"].as_f64()?));
    let mut frames = Vec::new();
    for (i, c) in cams.iter().enumerate() {
        let (w, h) = (c["width"].as_u64().unwrap_or(0) as usize, c["height"].as_u64().unwrap_or(0) as usize);
        if w < 2 || h < 2 {
            return Err(format!("request: camera {i} needs its width and height"));
        }
        let mut pix = vec![0; w * h];
        input.read_exact(&mut pix).map_err(|e| format!("camera {i} frame: {e}"))?;
        frames.push((w, h, pix));
    }
    let imgs: Vec<Gray> = frames.iter().map(|(w, h, pix)| Gray { width: *w, height: *h, pix }).collect();
    let rings = Rings::from_dartcade(&req["rings"]);
    let fits: Vec<Result<Fit, String>> = cams
        .iter()
        .zip(&imgs)
        .map(|(c, img)| {
            if let Some(twenty) = point(&c["twenty"]) {
                calibrate::auto_calibrate(*img, twenty, &rings)
            } else if let Some(clicks) = c["clicks"].as_array() {
                calibrate::from_clicks(&clicks.iter().filter_map(point).collect::<Vec<_>>())
            } else if let Some(h) = homography(&c["previous"]) {
                calibrate::from_previous(*img, &h, &rings)
            } else if let Some(h) = homography(&c["homography"]) {
                calibrate::refine(*img, &h, &rings)
            } else {
                Err("no twenty, clicks, previous or homography".into())
            }
        })
        .collect();
    if req["fit_rings"].as_bool() != Some(true) {
        return Ok(json!({"cameras": fits.into_iter().map(fit_json).collect::<Vec<_>>(), "rings": rings.to_dartcade()}));
    }
    let homs = fits.iter().enumerate().map(|(i, f)| f.as_ref().map(|f| f.homography).map_err(|e| format!("camera {i}: {e}"))).collect::<Result<Vec<_>, _>>()?;
    let (rings, fits) = calibrate::fit_rings(&imgs, &homs, rings)?;
    Ok(json!({"cameras": fits.into_iter().map(|f| fit_json(Ok(f))).collect::<Vec<_>>(), "rings": rings.to_dartcade()}))
}

fn main() {
    opencv::core::set_num_threads(1).unwrap(); // see Board::detect
    let stdin = std::io::stdin();
    let mut input = stdin.lock();
    let mut out = std::io::stdout().lock();
    if std::env::args().nth(1).as_deref() == Some("calibrate") {
        let mut line = String::new();
        input.read_line(&mut line).unwrap();
        let answer = calibration(&line, &mut input).unwrap_or_else(|e| json!({"error": e}));
        writeln!(out, "{answer}").unwrap();
        return;
    }
    let mut line = String::new();
    input.read_line(&mut line).unwrap();
    let parsed = serde_json::from_str::<Value>(&line).map_err(|e| format!("config: {e}")).and_then(|c| board_of(&c));
    let (board, sizes) = match parsed {
        Ok(b) => b,
        Err(e) => {
            writeln!(out, "{}", json!({"error": e})).unwrap();
            std::process::exit(1);
        }
    };
    writeln!(out, "{}", json!({"v": VERSION, "ready": true})).unwrap();
    out.flush().unwrap();
    let mut buf = Vec::new();
    loop {
        let mut frames = Vec::with_capacity(3 * sizes.len());
        for &(w, h) in sizes.iter().cycle().take(3 * sizes.len()) {
            buf.resize((w * h) as usize, 0);
            if input.read_exact(&mut buf).is_err() {
                return; // EOF, also mid-request: the bridge went away
            }
            frames.push(Mat::new_rows_cols_with_data(h, w, &buf).unwrap().try_clone().unwrap());
        }
        writeln!(out, "{}", answer(&board, &frames)).unwrap();
        out.flush().unwrap();
    }
}
