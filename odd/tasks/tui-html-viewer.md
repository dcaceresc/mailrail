# Visor HTML dentro de la TUI

Integrar el visor HTML experimental en la aplicación real: ver el correo renderizado en el panel de vista previa y poder abrirlo a pantalla completa.

## Specs

**S1.** El usuario pide: «quiero una prueba real donde inicie en go run . y pueda ver como se ven los correos».

**S2.** Decisión del usuario sobre la presentación: «quiero que se muestre sobre el panel de vista prueba pero agregar la opcion de abrir en una pestaña a pantalla completa».

**S3.** `go run .` sigue arrancando la TUI como hasta ahora: sin argumentos nuevos obligatorios y sin cambiar el comportamiento de los comandos existentes ni de la sesión de Google.

**S4.** En el panel de vista previa, un mensaje con HTML se muestra renderizado; el panel conserva su tamaño y su posición, y el resto de la interfaz no cambia.

**S5.** Desde ese mensaje, una tecla abre el visor a pantalla completa y `Esc` vuelve a la TUI en el mismo estado (mismo mensaje, misma posición de la lista). En pantalla completa funcionan scroll, enlaces, selección y portapapeles.

**S6.** Si el renderizador no está disponible (`$MAILRAIL_RENDERER` sin definir o binario que falla), la aplicación no se rompe: cae al texto plano que ya muestra hoy y lo dice en el panel.

**S7.** Ninguna prueba se debilita ni se elimina para conseguir lo anterior.

**S8.** A pantalla completa, las imágenes del correo se dibujan con SIXEL cuando la terminal lo soporta, el ratón desplaza y selecciona, y la copia escribe en el portapapeles; sin soporte gráfico se ven marcadores en su sitio y se dice cuál de los dos caminos se usó.

## Tasks

| ID | Tarea | Specs | Ruta | Commit |
| --- | --- | --- | --- | --- |
| T1 | Visor a pantalla completa desde la bandeja, con `o` y `Esc` para volver | S1 S3 S5 S7 | inline | — |
| T2 | Correo renderizado dentro del panel de vista previa | S1 S2 S4 S6 S7 | worker | — |
| T4 | Salida, imágenes, ratón y portapapeles del visor incrustado | S5 S7 | worker | — |
| T3 | Documentación de uso y verificación en la máquina real | S1 S2 S5 | inline | — |

## Log

**L1.** «quiero una prueba real donde inicie en go run . y pueda ver como se ven los correos»

**L2.** «quiero que se muestre sobre el panel de vista prueba pero agregar la opcion de abrir en una pestaña a pantalla completa»

**L3.** Restricción ya vigente: correos reales exigen la sesión de Google ya configurada; no se añaden credenciales ni datos reales a Git, pruebas ni documentos.
