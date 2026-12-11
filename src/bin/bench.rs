//! Benchmark the detector on a labelled Dartcade vision dataset.
//!
//!   bench DATASET OUT [--calibrate] [--min-right PCT] [--against JUNIT] [--repeat N] [--cv-threads N]
//!
//! Prints the tallies, writes OUT/junit.xml (one test per dart, named "<id> <label segment>")
//! and OUT/darts.tsv, and OUT/report.json: every wrong dart with what the detector saw, which
//! `dartcade-vision-station report` turns into a page. --against JUNIT, an earlier run's report,
//! also writes OUT/against.md: the two runs' scores, the darts that fail now but didn't then, and
//! the ones fixed.
//! --calibrate calibrates every camera anew for each calibration the dataset was recorded with:
//! from its first empty board and a click where that calibration puts the 20, then the rings
//! measured. It prints how far that lands from the recorded calibration and scores the darts with it.
//! --min-right PCT exits 1 when fewer than PCT % of all the labelled changes are right.
//! --repeat N times each dart's detection N times and keeps the median (a CPU that scales
//! its clock runs a lone few-millisecond burst slowly, which a live 30 fps loop does not).
//! --cv-threads N sets OpenCV's own thread pool (default 1, see `Board::detect`).
//! OUT holds nothing from the images, but keep it out of git anyway.

use dartcade_vision::calibrate::{self, Gray};
use dartcade_vision::detect::{Camera, Params};
use dartcade_vision::geometry::{BoardPoint, Homography, ImagePoint};
use dartcade_vision::scoring::Rings;
use dartcade_vision::{Board, Outcome};
use opencv::core::Mat;
use opencv::prelude::*;
use serde_json::{json, Value};
use std::collections::BTreeMap;
use std::fmt::Write as _;
use std::path::{Path, PathBuf};
use std::time::Instant;

struct Record {
    id: String,
    dir: PathBuf,
    index: i64,
    secs: i64,
    json: Value,
}

/// Seconds from an id like 20261209-174335-0044; only differences on one day matter.
fn id_secs(id: &str) -> i64 {
    let n = |s: &str| s.parse::<i64>().unwrap_or(0);
    let (d, t) = (&id[..8], &id[9..15]);
    (n(&d[..4]) * 372 + n(&d[4..6]) * 31 + n(&d[6..8])) * 86400 + n(&t[..2]) * 3600 + n(&t[2..4]) * 60 + n(&t[4..6])
}

fn load_records(dataset: &Path) -> Vec<Record> {
    let mut ids: Vec<String> = std::fs::read_dir(dataset)
        .expect("read dataset")
        .filter_map(|e| e.ok())
        .filter(|e| e.path().join("record.json").exists())
        .map(|e| e.file_name().to_string_lossy().into_owned())
        .collect();
    ids.sort();
    ids.into_iter()
        .map(|id| {
            let dir = dataset.join(&id);
            let json: Value = serde_json::from_str(&std::fs::read_to_string(dir.join("record.json")).unwrap()).unwrap();
            Record { index: json["index"].as_i64().unwrap_or(0), secs: id_secs(&id), id, dir, json }
        })
        .collect()
}

/// An 8-bit gray PNG, as the bridge records them.
fn gray(path: &Path) -> Mat {
    let file = std::fs::File::open(path).unwrap_or_else(|e| panic!("{}: {e}", path.display()));
    let mut reader = png::Decoder::new(std::io::BufReader::new(file)).read_info().expect("png");
    let mut buf = vec![0; reader.output_buffer_size().expect("png size")];
    let info = reader.next_frame(&mut buf).expect("png");
    assert!(info.color_type == png::ColorType::Grayscale && info.bit_depth == png::BitDepth::Eight, "{}: not 8-bit gray", path.display());
    Mat::new_rows_cols_with_data(info.height as i32, info.width as i32, &buf[..info.buffer_size()]).unwrap().try_clone().unwrap()
}

fn point(v: &Value) -> Option<BoardPoint> {
    Some(BoardPoint { x: v["X"].as_f64()?, y: v["Y"].as_f64()? })
}

struct Dart {
    name: String,
    kind: String,
    found: bool,
    right: bool,
    detected: Option<String>,
    err_mm: Option<f64>,
    ms: f64,
    detail: String,
}

impl Dart {
    /// What was found against the label.
    fn message(&self) -> String {
        let label = self.name.split(' ').nth(1).unwrap_or("");
        match (&self.detected, self.err_mm) {
            (None, _) => format!("no dart found, label {label}"),
            (Some(s), Some(e)) => format!("detected {s}, label {label}, {e:.1} mm off"),
            (Some(s), None) => format!("detected {s}, label {label}"),
        }
    }
}

/// The label kinds scored: a dart placed by its tip or by its segment, a dart that missed the
/// board, and changes that are no dart (nothing new, or a dart that fell out).
const KINDS: [&str; 5] = ["tip", "segment", "miss", "nodart", "bounce"];

/// A miss scores nothing wherever it is, so any miss matches a miss.
fn right(kind: &str, label: &str, detected: Option<&str>) -> bool {
    let miss = |s: &str| s.starts_with('M');
    match (kind, detected) {
        ("nodart" | "bounce", d) => d.is_none(),
        (_, None) => false,
        ("miss", Some(d)) => miss(d),
        (_, Some(d)) => d == label || (miss(d) && miss(label)),
    }
}

fn quantile(v: &[f64], p: f64) -> f64 {
    let mut e = v.to_vec();
    e.sort_by(f64::total_cmp);
    e[(p * (e.len() - 1) as f64) as usize]
}

fn tally(darts: &[&Dart]) -> String {
    let n = darts.len() as f64;
    let pct = |k: usize| 100.0 * k as f64 / n.max(1.0);
    let found = darts.iter().filter(|d| d.found).count();
    let right = darts.iter().filter(|d| d.right).count();
    let errs: Vec<f64> = darts.iter().filter(|d| d.found).filter_map(|d| d.err_mm).collect();
    let mut out = format!("{:4} darts  found {:5.1}%  segment right {:5.1}%", darts.len(), pct(found), pct(right));
    if !errs.is_empty() {
        write!(out, "  tip error median {:5.1} mm  p90 {:5.1} mm", quantile(&errs, 0.5), quantile(&errs, 0.9)).unwrap();
    }
    out
}

fn xml_escape(s: &str) -> String {
    s.replace('&', "&amp;").replace('<', "&lt;").replace('>', "&gt;").replace('"', "&quot;")
}

/// Test name -> its failure message (`None`: passed), from a JUnit file this bench wrote.
fn read_junit(path: &Path) -> BTreeMap<String, Option<String>> {
    let xml = std::fs::read_to_string(path).unwrap_or_else(|e| panic!("{}: {e}", path.display()));
    let unescape = |s: &str| s.replace("&quot;", "\"").replace("&lt;", "<").replace("&gt;", ">").replace("&amp;", "&");
    let attr = |s: &str, a: &str| s.split(&format!(" {a}=\"")).nth(1).and_then(|s| s.split('"').next()).map(unescape);
    let mut out = BTreeMap::new();
    for case in xml.split("<testcase ").skip(1) {
        let body = case.split("</testcase>").next().unwrap_or("");
        let failure = body.split_once("<failure").map(|(_, f)| attr(f, "message").unwrap_or_default());
        out.insert(attr(case, "name").unwrap_or_default(), failure);
    }
    out
}

/// This run against an earlier one, as Markdown: the scores, the darts that fail now but didn't
/// then, and the ones fixed.
fn against(base: &BTreeMap<String, Option<String>>, darts: &[Dart]) -> String {
    let right = |n: usize, of: usize| format!("{:.1}% ({n} of {of})", 100.0 * n as f64 / of.max(1) as f64);
    let now = darts.iter().filter(|d| d.right).count();
    let then = base.values().filter(|f| f.is_none()).count();
    let delta = now as f64 / darts.len().max(1) as f64 - then as f64 / base.len().max(1) as f64;
    let verdict = if delta > 1e-9 { "better" } else if delta < -1e-9 { "worse" } else { "the same" };
    let mut md = format!("{} right, was {}: **{verdict}**\n", right(now, darts.len()), right(then, base.len()));
    let broke: Vec<&Dart> = darts.iter().filter(|d| !d.right && base.get(&d.name) == Some(&None)).collect();
    let fixed: Vec<(&Dart, &str)> = darts.iter().filter(|d| d.right).filter_map(|d| Some((d, base.get(&d.name)?.as_deref()?))).collect();
    let new = darts.iter().filter(|d| !base.contains_key(&d.name)).count();
    if !broke.is_empty() {
        writeln!(md, "\nFailing now, right before ({}):\n", broke.len()).unwrap();
        for d in broke {
            writeln!(md, "- `{}`: {}", d.name, d.message()).unwrap();
        }
    }
    if !fixed.is_empty() {
        writeln!(md, "\nRight now, failing before ({}):\n", fixed.len()).unwrap();
        for (d, was) in fixed {
            writeln!(md, "- `{}`, was: {was}", d.name).unwrap();
        }
    }
    if new > 0 {
        writeln!(md, "\n{new} darts weren't in the earlier run.").unwrap();
    }
    md
}

fn homographies(rec: &Record) -> Vec<[f64; 9]> {
    let homs = rec.json["homographies"].as_array().expect("homographies");
    homs.iter().map(|h| std::array::from_fn(|i| h[i].as_f64().expect("homography"))).collect()
}

/// A calibration: every camera's homography (board -> image) and the board's rings.
type Calibration = (Vec<[f64; 9]>, Rings);

/// Every camera calibrated anew from the empty board in dir, clicked where `recorded` puts the
/// middle of the 20's bed, then the rings measured. Prints how far it lands from `recorded`.
fn calibrate_anew(dir: &Path, recorded: &Calibration) -> Result<Calibration, String> {
    let mats: Vec<Mat> = (0..recorded.0.len()).map(|c| gray(&dir.join(format!("before-{c}.png")))).collect();
    let imgs: Vec<Gray> = mats.iter().map(|m| Gray { width: m.cols() as usize, height: m.rows() as usize, pix: m.data_bytes().unwrap() }).collect();
    let mut fits = Vec::new();
    for (c, h) in recorded.0.iter().enumerate() {
        let to_image = |p: BoardPoint| -> ImagePoint {
            let w = h[6] * p.x + h[7] * p.y + h[8];
            ImagePoint::new((h[0] * p.x + h[1] * p.y + h[2]) / w, (h[3] * p.x + h[4] * p.y + h[5]) / w)
        };
        let fit = calibrate::auto_calibrate(imgs[c], to_image(BoardPoint { x: 0.0, y: 0.78 }), &recorded.1).map_err(|e| format!("camera {c}: {e}"))?;
        fits.push(fit.homography);
    }
    let (rings, fits) = calibrate::fit_rings(&imgs, &fits, Rings::REGULATION)?;
    for (c, (fit, h)) in fits.iter().zip(&recorded.0).enumerate() {
        // the most the two put the double ring apart
        let at = |h: &[f64; 9], a: f64| {
            let w = h[6] * a.cos() + h[7] * a.sin() + h[8];
            ((h[0] * a.cos() + h[1] * a.sin() + h[2]) / w, (h[3] * a.cos() + h[4] * a.sin() + h[5]) / w)
        };
        let apart = (0..180).map(|k| {
            let a = k as f64 * std::f64::consts::PI / 90.0;
            let (p, q) = (at(&fit.homography, a), at(h, a));
            (p.0 - q.0).hypot(p.1 - q.1)
        }).fold(0.0, f64::max);
        println!("  camera {c}: {} edges, fit {:.2} px ({:.2} mm), double ring at most {apart:.2} px from the recorded", fit.points, fit.error_px, fit.error_mm);
    }
    let mm = |r: &Rings| format!("{:.1} {:.1} {:.1} {:.1} {:.1}", r.bull25 * 170.0, r.treble_inner * 170.0, r.treble_outer * 170.0, r.double_inner * 170.0, 170.0);
    println!("  rings (mm) recorded {}  measured {}", mm(&recorded.1), mm(&rings));
    Ok((fits.iter().map(|f| f.homography).collect(), rings))
}

fn main() {
    let args: Vec<String> = std::env::args().collect();
    let usage = "usage: bench DATASET OUT [--calibrate] [--min-right PCT] [--against JUNIT] [--repeat N] [--cv-threads N]";
    let dataset = PathBuf::from(args.get(1).expect(usage));
    let out = PathBuf::from(args.get(2).expect(usage));
    let base = args.iter().position(|a| a == "--against").map(|i| read_junit(Path::new(&args[i + 1])));
    let repeat: usize = args.iter().position(|a| a == "--repeat").map_or(1, |i| args[i + 1].parse().expect(usage));
    let cv_threads: i32 = args.iter().position(|a| a == "--cv-threads").map_or(1, |i| args[i + 1].parse().expect(usage));
    let anew = args.iter().any(|a| a == "--calibrate");
    let min_right: Option<f64> = args.iter().position(|a| a == "--min-right").map(|i| args[i + 1].parse().expect(usage));
    opencv::core::set_num_threads(cv_threads).unwrap();
    std::fs::create_dir_all(&out).unwrap();

    let records = load_records(&dataset);
    let params = Params::default();
    let mut darts: Vec<Dart> = Vec::new();
    let mut wrong: Vec<Value> = Vec::new();

    // The calibration each dart is scored with: the recorded one, or with --calibrate one made
    // anew per recorded calibration
    let recorded = |rec: &Record| -> Calibration { (homographies(rec), Rings::from_dartcade(&rec.json["rings"])) };
    let mut made: Vec<(Calibration, Calibration)> = Vec::new();
    if anew {
        for rec in records.iter().filter(|r| r.index == 0) {
            let rc = recorded(rec);
            if made.iter().any(|(r, _)| *r == rc) {
                continue;
            }
            println!("calibrating from {}", rec.id);
            let t0 = Instant::now();
            match calibrate_anew(&rec.dir, &rc) {
                Ok(c) => {
                    println!("  in {:.1} s", t0.elapsed().as_secs_f64());
                    made.push((rc, c));
                }
                Err(e) => println!("  failed: {e}"),
            }
        }
    }

    for (i, rec) in records.iter().enumerate() {
        let label = &rec.json["label"];
        let kind = label["kind"].as_str().unwrap_or("");
        if !KINDS.contains(&kind) {
            continue;
        }
        let label_seg = label["segment"].as_str().unwrap_or(kind).to_string();
        let label_tip = point(&label["tip"]);

        // The visit's empty board: walk back while index keeps falling within a minute.
        let mut j = i;
        while j > 0 && records[j - 1].index < records[j].index && records[j].secs - records[j - 1].secs < 60 {
            j -= 1;
        }

        let rc = recorded(rec);
        let (homs, rings) = if anew {
            match made.iter().find(|(r, _)| *r == rc) {
                Some((_, c)) => c.clone(),
                None => continue, // its calibration couldn't be made anew
            }
        } else {
            rc
        };
        let cams = homs.len();
        let before: Vec<Mat> = (0..cams).map(|c| gray(&rec.dir.join(format!("before-{c}.png")))).collect();
        let after: Vec<Mat> = (0..cams).map(|c| gray(&rec.dir.join(format!("after-{c}.png")))).collect();
        let empty: Vec<Mat> = (0..cams).map(|c| gray(&records[j].dir.join(format!("before-{c}.png")))).collect();
        let (w, h) = (before[0].cols(), before[0].rows());

        let cameras: Vec<Camera> = homs
            .iter()
            .map(|v| {
                let m = [[v[0], v[1], v[2]], [v[3], v[4], v[5]], [v[6], v[7], v[8]]];
                Camera::new(Homography::from_board_to_image(m).expect("singular homography"), 0.5, w, h).unwrap()
            })
            .collect();
        let board = Board { cameras, params, rings };

        let mut times = Vec::with_capacity(repeat);
        let mut result = None;
        for _ in 0..repeat.max(1) {
            let t0 = Instant::now();
            result = Some(board.detect(&empty, &before, &after).expect("detect"));
            times.push(t0.elapsed().as_secs_f64() * 1e3);
        }
        let (outcome, reads) = result.unwrap();
        let ms = quantile(&times, 0.5);

        let (found, detected, err_mm, method) = match &outcome {
            Outcome::Dart(t) => {
                let err = label_tip.map(|l| (t.point.x - l.x).hypot(t.point.y - l.y) * 170.0);
                (true, Some(t.segment.name.clone()), err, format!("{:?}", t.agreement))
            }
            Outcome::Bounce => (false, None, None, "Bounce".into()),
            Outcome::Nothing => (false, None, None, "Nothing".into()),
        };
        let mut detail = format!("empty={} method={method}", records[j].id);
        for (c, r) in reads.iter().enumerate() {
            let tip = r.board.map_or("-".into(), |b| format!("({:.3},{:.3})", b.x, b.y));
            write!(detail, "\tcam{c} reject={} added={} removed={} line={} tip={tip}", r.reject as u8, r.added_px, r.removed_px, r.line.is_some() as u8).unwrap();
        }
        let dart = Dart {
            name: format!("{} {}", rec.id, label_seg),
            kind: kind.to_string(),
            right: right(kind, &label_seg, detected.as_deref()),
            found,
            detected,
            err_mm,
            ms,
            detail,
        };
        let pt = |p: BoardPoint| json!({"X": p.x, "Y": p.y});
        if !dart.right {
            let sightings: Vec<Value> = reads
                .iter()
                .enumerate()
                .filter(|(_, r)| !r.reject)
                .filter_map(|(c, r)| Some(json!({"Cam": c, "Tip": pt(r.board?), "Pixel": {"X": r.tip_px?.0, "Y": r.tip_px?.1}})))
                .collect();
            let tip = match &outcome {
                Outcome::Dart(t) => pt(t.point),
                _ => Value::Null,
            };
            wrong.push(json!({
                "id": rec.id, "dir": std::fs::canonicalize(&rec.dir).unwrap_or_else(|_| rec.dir.clone()).to_string_lossy(),
                "label": label_seg, "segment": dart.detected.clone().unwrap_or_default(), "found": found, "verdict": dart.message(),
                "labelTip": label_tip.map(pt), "tip": tip, "sightings": sightings,
                "homographies": homs, "rings": board.rings.to_dartcade(),
            }));
        }
        darts.push(dart);
    }

    let mut summary = String::new();
    for kind in KINDS {
        let set: Vec<&Dart> = darts.iter().filter(|d| d.kind == kind).collect();
        if !set.is_empty() {
            writeln!(summary, "{kind:<12} {}", tally(&set)).unwrap();
        }
    }
    let right_pct = 100.0 * darts.iter().filter(|d| d.right).count() as f64 / darts.len().max(1) as f64;
    writeln!(summary, "{:<12} {} labelled changes, {right_pct:.1}% right", "all", darts.len()).unwrap();
    print!("{summary}");

    let mut xml = String::from("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n");
    let failures = darts.iter().filter(|d| !d.right).count();
    writeln!(xml, "<testsuite name=\"vision bench rust\" tests=\"{}\" failures=\"{failures}\">", darts.len()).unwrap();
    let mut tsv = String::from("test\tresult\tms\tdetail\n");
    for d in &darts {
        let msg = d.message();
        let open = format!("  <testcase classname=\"vision.{}\" name=\"{}\" time=\"{:.4}\">", d.kind, xml_escape(&d.name), d.ms / 1e3);
        if d.right {
            writeln!(xml, "{open}</testcase>").unwrap();
        } else {
            let m = xml_escape(&msg);
            writeln!(xml, "{open}\n    <failure message=\"{m}\">{m}</failure>\n  </testcase>").unwrap();
        }
        writeln!(tsv, "{}\t{}\t{:.2}\t{}", d.name, if d.right { "ok".to_string() } else { msg }, d.ms, d.detail).unwrap();
    }
    xml.push_str("</testsuite>\n");
    std::fs::write(out.join("junit.xml"), xml).unwrap();
    std::fs::write(out.join("darts.tsv"), tsv).unwrap();
    let report = json!({"summary": summary, "total": darts.len(), "wrong": wrong});
    std::fs::write(out.join("report.json"), report.to_string()).unwrap();

    let ms: Vec<f64> = darts.iter().map(|d| d.ms).collect();
    if !ms.is_empty() {
        let max = ms.iter().cloned().fold(0.0, f64::max);
        println!("time per dart  median {:.1} ms  p90 {:.1} ms  max {:.1} ms  (3 cameras, one thread each)", quantile(&ms, 0.5), quantile(&ms, 0.9), max);
    }

    if let Some(base) = base {
        let md = against(&base, &darts);
        std::fs::write(out.join("against.md"), &md).unwrap();
        println!("against the earlier run: {} (details in {})", md.lines().next().unwrap_or(""), out.join("against.md").display());
    }
    println!("junit: {}", out.join("junit.xml").display());
    if let Some(min) = min_right {
        if right_pct < min {
            println!("FAIL: {right_pct:.1}% right, below {min}%");
            std::process::exit(1);
        }
    }
}
