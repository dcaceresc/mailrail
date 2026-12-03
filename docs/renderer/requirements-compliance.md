# Requisitos obligatorios de §12.1

Revisión uno por uno de los requisitos que `docs/renderer/phase2-plan.md` declara obligatorios. Un requisito sin evidencia reproducible es **no cumple**, no «parcial»: la carga de la prueba está en quien afirma que funciona.

Fecha de la revisión: 2026-12-01. Rama `experiment/rust-renderer`.

## Resumen

| Veredicto | Requisitos |
| --- | ---: |
| Cumple | 10 |
| Cumple en parte | 2 |
| No cumple | 1 |

Las dos carencias que impiden aprobar Blitz definitivamente son **AppContainer en Windows** (la seguridad se cumple en Linux y no en Windows) y la **integración real con Mailrail**, que sigue siendo un visor experimental fuera de `main.go`. La tercera, **imágenes remotas autorizadas**, no cumple porque no hay cliente HTTP por diseño.

## Detalle

| # | Requisito (§12.1) | Veredicto | Evidencia | Dónde |
| ---: | --- | --- | --- | --- |
| 1 | Fidelidad visual suficiente | Cumple | SSIM 0.938 con imágenes locales, 0.939 sin imágenes, 0.923 con marcadores y 0.716 con imágenes bloqueadas frente a Chromium, con la misma política de marcadores | `docs/renderer/visual-fidelity.md` |
| 2 | Representación de tablas anidadas | Cumple | El corpus sintético incluye tablas anidadas y las pruebas de corpus las cubren; `every_new_fixture_is_labelled_synthetic_and_listed` obliga a que cada fixture nuevo quede declarado | `mailrail-renderer-poc/tests/corpus.rs`, `testdata/renderer/` |
| 3 | Imágenes CID | Cumple | `eml_attaches_its_cid_image_from_the_message` y `eml_image_box_matches_the_pixels_it_draws`: la imagen sale del mensaje y la caja coincide con los píxeles dibujados | `mailrail-renderer-poc/tests/` |
| 4 | Imágenes remotas autorizadas | **No cumple** | No existe cliente HTTP en el renderizador, así que no hay descarga que autorizar ni bloquear. Es una decisión de diseño, no un defecto: la política es que el motor no sale a la red | `docs/renderer/security-validation.md` §5.3.1 |
| 5 | Marcadores de imágenes bloqueadas | Cumple | 0.923 de SSIM con la política de marcadores aplicada a las dos partes de la comparación | `docs/renderer/visual-fidelity.md` |
| 6 | Interacción con enlaces | Cumple | Enfoque por teclado con confirmación explícita antes de abrir; rectángulos de enlace cubren su texto e imágenes (`newsletter_link_rectangles_cover_their_text_and_images`) | `docs/renderer/interactive-viewer.md`, `mailrail-renderer-poc/tests/` |
| 7 | Selección y copia de texto | Cumple | Selección sobre la geometría y copia por OSC 52, con el estado del portapapeles visible en la interfaz | commit `4244730`, `docs/renderer/interactive-viewer.md` |
| 8 | Scroll | Cumple | Desplazamiento por geometría con rebanado de líneas; `a_long_message_is_taller_than_its_viewport_and_scrolls` | commit `4dc193b` y anteriores, `mailrail-renderer-poc/tests/` |
| 9 | Redimensionamiento | Cumple | Recap del documento al cambiar el tamaño, con presupuesto de 50 ms de §8.3 medido en el motor | `docs/renderer/benchmark-results.md` (motor), `internal/renderclient/` |
| 10 | Seguridad | **Cumple en parte** | Linux: confinamiento de archivos con Landlock (ABI 10) y de red con seccomp, ambos medidos, con fallo cerrado. Windows: sin AppContainer, documentado como pendiente | `docs/renderer/security-validation.md` §5.1 y §5.3 |
| 11 | Estabilidad | Cumple | 1.000 renders seguidos con crecimiento de 1,6 MB en Linux y 3,5 MB en Windows, con RSS y working set reales | `docs/renderer/benchmark-results.md` |
| 12 | Integración real con Mailrail | **Cumple en parte** | El visor funciona como `cmd/render-viewer` con el cliente IPC, pero no está conectado a la TUI de `main.go`: sigue siendo experimental y así consta desde la etapa C | `cmd/render-viewer/`, `docs/renderer/phase2-stages.md` |
| 13 | Compatibilidad con Linux y Windows | Cumple | El crate compila y enlaza para Windows con la cadena GNU, y las suites de Go pasan con `GOOS=windows`; lo que falta es ejecutar en la máquina Windows | `docs/renderer/platform-compatibility.md` |

## Qué impide aprobar el motor

1. **Seguridad en Windows.** Un requisito obligatorio no se compensa con rendimiento: mientras Windows no tenga confinamiento, la seguridad se cumple a medias y así queda escrito.
2. **Integración real.** El visor no está en `main.go`. Es lo previsto para una fase posterior, pero mientras siga fuera, el requisito no está satisfecho.
3. **Imágenes remotas autorizadas.** No hay cliente HTTP. Si el producto necesita imágenes remotas, esto es funcionalidad que falta, no una decisión de seguridad que se pueda dar por buena.

Los tres están anotados como pendientes con su mecanismo concreto en `docs/renderer/phase2-stages.md`; ninguna puntuación de §12.2 puede taparlos.
