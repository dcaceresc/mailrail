# Plan de Implementación: Renderizado Híbrido de Correos (Texto + Gráfico) en Bubble Tea

Este plan describe la arquitectura y los pasos técnicos para renderizar correos HTML/CSS en una aplicación TUI desarrollada en **Go con Bubble Tea**, combinando una vista de lectura rápida en texto enriquecido con una vista previa gráfica fiel al navegador.

---

## 1. Arquitectura General

El visor de correos operará bajo dos estados conmutables dentro del `tea.Model` principal, ejecutando los procesos pesados de forma asíncrona mediante `tea.Cmd`:

* **Modo Texto (`modeText` - Por defecto):** Limpieza de HTML -> Conversión a Markdown -> Estilizado ANSI -> Scroll fluido.
* **Modo Gráfico (`modeGraphic` - Bajo demanda con tecla `v`):** Renderizado en navegador headless -> Captura de imagen -> Dibujo en terminal vía protocolos gráficos (Kitty / Sixel / iTerm2) o apertura externa como fallback.

---

## 2. Dependencias del Proyecto (Go Modules)

### Modo Texto
* **Sanitización HTML:** `://github.com`
* **HTML a Markdown:** `://github.com`
* **Renderizado Markdown ANSI:** `://github.com`
* **Contenedor con Scroll:** `://github.com`

### Modo Gráfico
* **Navegador Headless:** `://github.com` (o `://github.com`)
* **Renderizado de Imágenes en Terminal:** `://github.com` (o `://github.com`)

---

## 3. Fases de Desarrollo

### Fase 1: Pipeline de Modo Texto (Lectura Rápida y Limpia)
1. **Extracción MIME:** Obtener la parte `text/html` del correo (o usar `text/plain` si no existe HTML).
2. **Limpieza y Seguridad:**
   * Eliminar etiquetas `<style>`, `<script>`, `<head>`, comentarios y píxeles de seguimiento usando `bluemonday` con una política personalizada que conserve encabezados, párrafos, listas, enlaces y tablas básicas.
3. **Conversión y Estilizado:**
   * Transformar el HTML limpio a Markdown usando `html-to-markdown`.
   * Pasar el Markdown por `glamour.NewTermRenderer()` ajustando el parámetro `WithWordWrap(width)` al ancho actual de la ventana de Bubble Tea.
4. **Integración en UI:**
   * Cargar el string resultante en `viewport.SetContent()` para permitir navegación vertical con teclado y ratón.

### Fase 2: Pipeline de Modo Gráfico (Fidelidad HTML + CSS)
1. **Detección de Capacidades:**
   * Al iniciar la app, verificar si la terminal soporta gráficos (Kitty, WezTerm, Ghostty, iTerm2, Sixel) mediante `go-termimg` o variables de entorno (`TERM`, `WT_SESSION`, etc.).
2. **Motor Headless Persistente:**
   * Iniciar una única instancia oculta de Chromium en segundo plano al abrir el módulo de lectura (evita la latencia de abrir y cerrar el navegador en cada correo).
   * Cargar el HTML del correo en una pestaña nueva ajustando el `viewport` del navegador al ancho en píxeles equivalente al panel de la terminal.
3. **Captura y Paginación/Scroll:**
   * Tomar una captura de pantalla completa (`image.Image`).
   * Implementar recorte vertical (`SubImage`) sincronizado con el desplazamiento del usuario para simular scroll sin romper el renderizado de `View()` en Bubble Tea.
   * Convertir el recorte a secuencias de escape (Kitty/Sixel/iTerm2) e imprimirlo en el panel.
4. **Fallback Automático:**
   * Si la terminal del usuario solo soporta texto, al presionar `v` guardar el HTML en un archivo temporal (`/tmp/mail-preview.html`) y abrirlo en el navegador del sistema (`xdg-open`, `open`, `start`).

### Fase 3: Asíncronía, Caché y Privacidad
1. **Ejecución No Bloqueante (`tea.Cmd`):**
   * Ejecutar tanto la conversión con `glamour` como la captura headless dentro de comandos asíncronos (`tea.Cmd`) mostrando un `bubbles/spinner` mientras procesa.
2. **Sistema de Caché en Memoria:**
   * Indexar los resultados renderizados (string ANSI y `image.Image`) usando el `Message-ID` y el ancho de pantalla (`width`) como clave para que volver a abrir un correo sea instantáneo.
3. **Control de Privacidad (Estilo Thunderbird):**
   * En modo gráfico, interceptar las peticiones de red del navegador headless para bloquear imágenes remotas por defecto y añadir un atajo (ej. `i`) para "Cargar contenido remoto" bajo consentimiento del usuario.

---

## 4. Checklist de Implementación

- [ ] Configurar `bluemonday` + `html-to-markdown` + `glamour` en un paquete `renderer/text`.
- [ ] Conectar el resultado al componente `bubbles/viewport` y manejar `tea.WindowSizeMsg` para reajustar el *word-wrap*.
- [ ] Implementar gestor de navegador headless singleton en `renderer/graphic`.
- [ ] Integrar detección de protocolos gráficos (Kitty/Sixel/iTerm2) con fallback al navegador del sistema.
- [ ] Añadir caché por `Message-ID` + `width` e interruptor de carga de imágenes remotas.

