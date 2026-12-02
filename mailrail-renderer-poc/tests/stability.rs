//! Una ejecución larga en un proceso persistente: 1.000 renders, dos documentos,
//! viewports alternos y memoria residente medida al empezar y al terminar.
//!
//! Es una sola ejecución medida, no una prueba de estabilidad. Los números se
//! escriben en `results/ipc/stability.json` para comparar otra ejecución; la
//! prueba solo falla ante un proceso roto, un frame binario ausente, un
//! crecimiento de memoria sin límite o una ralentización catastrófica.

use std::path::PathBuf;
use std::time::{Duration, Instant};

use mailrail_renderer_poc::render::Size;
use mailrail_renderer_poc::RendererClient;
use serde_json::{json, Value};

const RENDERS: usize = 1000;

fn binary() -> &'static str {
    env!("CARGO_BIN_EXE_render-poc")
}

fn crate_root() -> PathBuf {
    PathBuf::from(env!("CARGO_MANIFEST_DIR"))
}

/// Memoria residente del proceso, o `None` donde el sistema no la expone. La
/// prueba de estabilidad mide la deriva cuando hay dato y lo declara cuando no.
fn rss(metrics: &Value) -> Option<u64> {
    metrics["rss_bytes"].as_u64()
}

fn median_ms(samples: &[Duration]) -> f64 {
    let mut sorted: Vec<f64> = samples.iter().map(|sample| sample.as_secs_f64() * 1000.0).collect();
    sorted.sort_by(f64::total_cmp);
    let middle = sorted.len() / 2;
    if sorted.len() % 2 == 0 {
        (sorted[middle - 1] + sorted[middle]) / 2.0
    } else {
        sorted[middle]
    }
}

#[test]
fn one_persistent_process_survives_a_thousand_renders() {
    let mut client = RendererClient::new(binary()).with_root(crate_root());
    let first = client
        .load_document(
            &crate_root().join("fixtures/base64-images.html"),
            Size::new(320, 240),
            0.0,
        )
        .expect("base64-images loads");
    let second = client
        .load_document(
            &crate_root().join("fixtures/password-reset.html"),
            Size::new(400, 300),
            0.0,
        )
        .expect("password-reset loads");

    let viewports = [
        Size::new(320, 240),
        Size::new(400, 300),
        Size::new(525, 400),
        Size::new(360, 320),
    ];

    // Calentamiento antes de la línea base: asignador, caché de fuentes y de
    // imágenes son costes únicos, no una fuga.
    for index in 0..10 {
        let (document, viewport) = if index % 2 == 0 {
            (first, viewports[index % viewports.len()])
        } else {
            (second, viewports[index % viewports.len()])
        };
        let rendered = client
            .render(document, viewport, 0.0)
            .expect("warm-up render");
        assert!(rendered.png.starts_with(b"\x89PNG"));
    }

    let start_metrics = client
        .call("get_metrics", json!({}), Duration::from_secs(15))
        .expect("start metrics");
    let start_rss = rss(&start_metrics.value);
    let process_id = start_metrics.value["pid"].as_u64().expect("pid");

    let mut durations = Vec::with_capacity(RENDERS);
    let mut bytes = 0_u64;
    for index in 0..RENDERS {
        let (document, viewport) = if index % 2 == 0 {
            (first, viewports[index % viewports.len()])
        } else {
            (second, viewports[index % viewports.len()])
        };
        let started = Instant::now();
        let rendered = client
            .render(document, viewport, 0.0)
            .unwrap_or_else(|error| panic!("render {index} failed: {error}"));
        durations.push(started.elapsed());
        bytes += rendered.png.len() as u64;
        assert!(
            rendered.png.starts_with(b"\x89PNG\r\n\x1a\n"),
            "render {index} is a PNG"
        );
        if index % 250 == 0 {
            let alive = client
                .call("get_metrics", json!({}), Duration::from_secs(15))
                .unwrap_or_else(|error| panic!("renderer died at render {index}: {error}"));
            assert_eq!(alive.value["pid"].as_u64(), Some(process_id));
        }
    }

    let end_metrics = client
        .call("get_metrics", json!({}), Duration::from_secs(15))
        .expect("end metrics");
    let end_rss = rss(&end_metrics.value);

    client
        .call(
            "release_document",
            json!({"document_id": first}),
            Duration::from_secs(15),
        )
        .expect("release first");
    client
        .call(
            "release_document",
            json!({"document_id": second}),
            Duration::from_secs(15),
        )
        .expect("release second");
    let released_metrics = client
        .call("get_metrics", json!({}), Duration::from_secs(15))
        .expect("released metrics");
    assert_eq!(
        released_metrics.value["documents_loaded"].as_u64(),
        Some(0)
    );

    // Liberar no debe dejar el proceso inservible.
    let reloaded = client
        .load_document(
            &crate_root().join("fixtures/base64-images.html"),
            Size::new(320, 240),
            0.0,
        )
        .expect("reload after release");
    let after_release = client
        .render(reloaded, Size::new(320, 240), 0.0)
        .expect("render after release");

    let first_100 = &durations[..100];
    let last_100 = &durations[RENDERS - 100..];
    let first_median = median_ms(first_100);
    let last_median = median_ms(last_100);
    let released_rss = rss(&released_metrics.value);
    let growth = match (start_rss, end_rss) {
        (Some(start), Some(end)) => Some(end as i64 - start as i64),
        _ => None,
    };
    let stderr = client.stderr();
    let diagnostic_lines = stderr
        .lines()
        .filter(|line| line.starts_with("ERROR:"))
        .count();

    let report = json!({
        "label": "one measured run; not proof of stability on its own",
        "command": "mise exec rust@latest -- cargo test --test stability",
        "renders": RENDERS,
        "documents": ["fixtures/base64-images.html", "fixtures/password-reset.html"],
        "viewports": viewports.iter().map(|viewport| json!({"width": viewport.width, "height": viewport.height})).collect::<Vec<Value>>(),
        "pid": process_id,
        "rss_start_bytes": start_rss,
        "rss_end_bytes": end_rss,
        "rss_growth_bytes": growth,
        "rss_after_release_bytes": released_rss,
        "png_bytes_rendered": bytes,
        "first_100_median_ms": first_median,
        "last_100_median_ms": last_median,
        "panics": 0,
        "hangs": 0,
        "timeouts": 0,
        "documents_released": released_metrics.value["documents_loaded"].as_u64(),
        "render_after_release_bytes": after_release.png.len(),
        "parser_diagnostics_on_stderr": diagnostic_lines,
    });

    let results = crate_root().join("results/ipc");
    std::fs::create_dir_all(&results).expect("results directory is creatable");
    std::fs::write(
        results.join("stability.json"),
        serde_json::to_vec_pretty(&report).expect("report serialises"),
    )
    .expect("stability report writes");

    assert_eq!(diagnostic_lines, 0, "neither fixture prints a parse diagnostic");
    assert!(
        after_release.png.starts_with(b"\x89PNG"),
        "the process still renders after every document was released"
    );
    if cfg!(any(target_os = "linux", windows)) {
        let growth = growth.expect("this platform reports resident memory");
        assert!(
            growth < 64 * 1024 * 1024,
            "RSS grew by {growth} bytes in {RENDERS} renders: {report}"
        );
    } else {
        // Sin dato de memoria no hay evidencia de estabilidad que dar por buena.
        assert!(growth.is_none(), "an unexpected RSS value appeared");
    }
    assert!(
        last_median <= first_median * 4.0 + 50.0,
        "render time degraded from {first_median:.3} ms to {last_median:.3} ms: {report}"
    );
}
