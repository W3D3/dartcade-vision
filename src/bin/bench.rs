//! Benchmark the detector on a labelled Dartcade vision dataset.
//!
//!   bench DATASET OUT [--go-junit GO_JUNIT] [--repeat N] [--cv-threads N]
//!
//! Prints the tallies, writes OUT/junit.xml (one test per dart, named "<id> <label segment>")
//! and OUT/darts.tsv, and with --go-junit lists the darts the two detectors disagree on.
//! --repeat N times each dart's detection N times and keeps the median (a CPU that scales
//! its clock runs a lone few-millisecond burst slowly, which a live 30 fps loop does not).
//! --cv-threads N sets OpenCV's own thread pool (default 1, see `Board::detect`).
//! OUT holds nothing from the images, but keep it out of git anyway.

use dartcade_vision::detect::{Camera, Params};
use dartcade_vision::geometry::{BoardPoint, Homography};
use dartcade_vision::scoring::Rings;
use dartcade_vision::{Board, Outcome};
use opencv::core::Mat;
use opencv::imgcodecs;
use opencv::prelude::*;
use serde_json::Value;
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

fn gray(path: &Path) -> Mat {
    let m = imgcodecs::imread(path.to_str().unwrap(), imgcodecs::IMREAD_GRAYSCALE).expect("imread");
    assert!(!m.empty(), "missing image {}", path.display());
    m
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

/// Test name -> passed, from a JUnit file written by either bench.
fn read_junit(path: &Path) -> BTreeMap<String, bool> {
    let xml = std::fs::read_to_string(path).expect("read go junit");
    let mut out = BTreeMap::new();
    for case in xml.split("<testcase ").skip(1) {
        let name = case.split(" name=\"").nth(1).and_then(|s| s.split('"').next()).unwrap_or("").to_string();
        let body = case.split("</testcase>").next().unwrap_or("");
        out.insert(name, !body.contains("<failure"));
    }
    out
}

fn main() {
    let args: Vec<String> = std::env::args().collect();
    let usage = "usage: bench DATASET OUT [--go-junit FILE] [--repeat N] [--cv-threads N]";
    let dataset = PathBuf::from(args.get(1).expect(usage));
    let out = PathBuf::from(args.get(2).expect(usage));
    let go_junit = args.iter().position(|a| a == "--go-junit").map(|i| PathBuf::from(&args[i + 1]));
    let repeat: usize = args.iter().position(|a| a == "--repeat").map_or(1, |i| args[i + 1].parse().expect(usage));
    let cv_threads: i32 = args.iter().position(|a| a == "--cv-threads").map_or(1, |i| args[i + 1].parse().expect(usage));
    opencv::core::set_num_threads(cv_threads).unwrap();
    std::fs::create_dir_all(&out).unwrap();

    let records = load_records(&dataset);
    let params = Params::default();
    let mut darts: Vec<Dart> = Vec::new();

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

        let homs = rec.json["homographies"].as_array().expect("homographies");
        let cams = homs.len();
        let before: Vec<Mat> = (0..cams).map(|c| gray(&rec.dir.join(format!("before-{c}.png")))).collect();
        let after: Vec<Mat> = (0..cams).map(|c| gray(&rec.dir.join(format!("after-{c}.png")))).collect();
        let empty: Vec<Mat> = (0..cams).map(|c| gray(&records[j].dir.join(format!("before-{c}.png")))).collect();
        let (w, h) = (before[0].cols(), before[0].rows());

        let cameras: Vec<Camera> = homs
            .iter()
            .map(|hv| {
                let v: Vec<f64> = hv.as_array().unwrap().iter().map(|x| x.as_f64().unwrap()).collect();
                let m = [[v[0], v[1], v[2]], [v[3], v[4], v[5]], [v[6], v[7], v[8]]];
                Camera::new(Homography::from_board_to_image(m).expect("singular homography"), 0.5, w, h).unwrap()
            })
            .collect();
        let board = Board { cameras, params, rings: Rings::from_dartcade(&rec.json["rings"]) };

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
        darts.push(Dart {
            name: format!("{} {}", rec.id, label_seg),
            kind: kind.to_string(),
            right: right(kind, &label_seg, detected.as_deref()),
            found,
            detected,
            err_mm,
            ms,
            detail,
        });
    }

    for kind in KINDS {
        let set: Vec<&Dart> = darts.iter().filter(|d| d.kind == kind).collect();
        if !set.is_empty() {
            println!("{kind:<12} {}", tally(&set));
        }
    }

    let mut xml = String::from("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n");
    let failures = darts.iter().filter(|d| !d.right).count();
    writeln!(xml, "<testsuite name=\"vision bench rust\" tests=\"{}\" failures=\"{failures}\">", darts.len()).unwrap();
    let mut tsv = String::from("test\tresult\tms\tdetail\n");
    for d in &darts {
        let label_seg = d.name.split(' ').nth(1).unwrap_or("");
        let msg = match (&d.detected, d.err_mm) {
            (None, _) => format!("no dart found, label {label_seg}"),
            (Some(s), Some(e)) => format!("detected {s}, label {label_seg}, {e:.1} mm off"),
            (Some(s), None) => format!("detected {s}, label {label_seg}"),
        };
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

    let ms: Vec<f64> = darts.iter().map(|d| d.ms).collect();
    if !ms.is_empty() {
        let max = ms.iter().cloned().fold(0.0, f64::max);
        println!("time per dart  median {:.1} ms  p90 {:.1} ms  max {:.1} ms  (3 cameras, one thread each)", quantile(&ms, 0.5), quantile(&ms, 0.9), max);
    }

    if let Some(go) = go_junit {
        let go = read_junit(&go);
        let rust: BTreeMap<String, bool> = darts.iter().map(|d| (d.name.clone(), d.right)).collect();
        let only = |a: &BTreeMap<String, bool>, b: &BTreeMap<String, bool>| -> Vec<String> {
            a.iter().filter(|(k, ok)| **ok && b.get(*k) == Some(&false)).map(|(k, _)| k.clone()).collect()
        };
        let (rust_only, go_only) = (only(&rust, &go), only(&go, &rust));
        let both = rust.iter().filter(|(k, ok)| **ok && go.get(*k) == Some(&true)).count();
        let neither = rust.iter().filter(|(k, ok)| !**ok && go.get(*k) == Some(&false)).count();
        println!("vs go: both right {both}, both wrong {neither}, rust only {}, go only {}", rust_only.len(), go_only.len());
        for n in &rust_only {
            println!("  rust right, go wrong: {n}");
        }
        for n in &go_only {
            println!("  go right, rust wrong: {n}");
        }
        let missing: Vec<&String> = rust.keys().filter(|k| !go.contains_key(*k)).collect();
        if !missing.is_empty() {
            println!("  not in the go run: {missing:?}");
        }
    }
    println!("junit: {}", out.join("junit.xml").display());
}
