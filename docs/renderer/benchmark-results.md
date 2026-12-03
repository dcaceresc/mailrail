# Mediciones frente a los presupuestos de §8.3

Qué se midió, con qué método y qué queda sin medir. La regla de este documento: una cifra sin método no es una medición, y una casilla vacía dice qué haría falta para llenarla.

Máquina: Omarchy Linux, kernel 7.2.15-4-omarchy. Fecha: 2026-12-01. Rama `experiment/rust-renderer`.

## Método

```bash
cd mailrail-renderer-poc
cargo build --release --locked
./target/release/render-poc bench fixtures/complex-tables.html 525 1000
./target/release/render-poc bench fixtures/newsletter.html 525 1000
```

`bench` informa del arranque en frío, el render en caliente y el pico de memoria residente leído de `VmHWM` en `/proc/self/status` —no de una estimación del asignador—. La vista es de 525×1000, el ancho típico de un panel de correo.

## Motor, en release

| Métrica | Medido (complex-tables) | Medido (newsletter) | Objetivo §8.3 | Veredicto |
| --- | ---: | ---: | ---: | --- |
| Arranque en frío | 60 ms | 30 ms | 500 ms | Cumple |
| Render en caliente | 24,95 ms | 49,61 ms | 100 ms | Cumple |
| Memoria base | 4,71 MB | 4,96 MB | 50 MB | Cumple |
| Memoria pico | 28,43 MB | 28,21 MB | 100 MB | Cumple |

El caso más caro de los dos es el de tablas complejas en arranque y el del boletín en render, que es lo esperable: el boletín tiene más nodos con estilos, y la tabla anidada cuesta más en la primera disposición.

## Un hallazgo que conviene registrar

**En compilación de depuración los mismos presupuestos fallan**: 510 ms de arranque en frío y 476 ms de render frente a 500 y 100 ms. La conclusión no es que el motor sea lento, sino que **los presupuestos solo tienen sentido medidos en release**. Cualquier comparación futura contra Servo o litehtml debe hacerse con la misma optimización, o no compara nada.

## Lo que sigue sin medir

| Métrica de §8.3 | Estado | Qué haría falta |
| --- | --- | --- |
| Redimensionamiento (50 ms) | Sin medir | Medir en el motor el recap completo tras cambiar el tamaño; `bench` no lo cubre |
| Latencia IPC sin imágenes (10 ms) | Medido en parte | La ida y vuelta del protocolo está medida en `docs/renderer/ipc-protocol.md`; falta la del ciclo completo desde la pulsación |
| Memoria total de Mailrail con visor activo (150 MB) | Sin medir | §8.4 completo |
| Primera representación visible en caliente (250 ms) | Sin medir | Requiere la TUI real y una marca de tiempo en el primer cuadro |

## Medición del visor completo (§8.4)

**No está hecha, y no se va a disimular.** Las siete situaciones que pide §8.4 —Mailrail sin visor, con renderizador iniciado, con un correo visible, con imágenes CID, con imágenes remotas autorizadas, durante el desplazamiento y durante el redimensionamiento— exigen ejecutar la TUI de `main.go`, que hoy no conoce el visor: el visor vive en `cmd/render-viewer`.

Lo que sí está medido a nivel de sesión, con los datos que el cliente ya produce:

| Hecho | Medido | Dónde |
| --- | ---: | --- |
| Salida por inactividad | 254 ms | `docs/renderer/ipc-protocol.md` |
| Cancelación de una petición en curso | 5,9 µs | `docs/renderer/ipc-protocol.md` |
| Crecimiento tras 1.000 renders (Linux) | 1,6 MB | `ipc-protocol.md`, prueba de estabilidad |
| Crecimiento tras 1.000 renders (Windows) | 3,5 MB | `platform-compatibility.md` |

Cuando el visor se integre en `main.go`, esta sección se completa con las siete mediciones y entonces §8.3 tendrá veredicto completo. Mientras tanto, el veredicto es: **el motor cabe en presupuesto con holgura; el producto todavía no se midió**.
