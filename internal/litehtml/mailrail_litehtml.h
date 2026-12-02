#ifndef MAILRAIL_LITEHTML_H
#define MAILRAIL_LITEHTML_H

#include <stddef.h>

#ifdef __cplusplus
extern "C" {
#endif

/*
 * Minimal C ABI over litehtml 0.10 and its cairo/pango container.
 *
 * The renderer never touches the network, never reads a file for the document
 * itself and never opens a window: the document arrives as UTF-8 bytes and the
 * result leaves as PNG bytes in memory. Images stay blocked, because
 * load_image() and get_image() draw nothing.
 */

/* Returns 1 when the native renderer is linked in, 0 otherwise. */
int mailrail_litehtml_available(void);

/* Returns the bundled litehtml version, such as "0.10". */
const char* mailrail_litehtml_version(void);

/*
 * Renders html_utf8 (NUL terminated) in a width x height viewport and stores a
 * malloc'd PNG image in *out_png with its length in *out_len.
 *
 * css_extra, when not NULL, is litehtml's user stylesheet and applies after
 * the document's own styles.
 *
 * Returns NULL on success. On failure it returns a human readable message owned
 * by the renderer (never free it), and leaves *out_png NULL and *out_len 0.
 */
const char* mailrail_litehtml_render(const char* html_utf8,
                                     const char* css_extra,
                                     int width,
                                     int height,
                                     unsigned char** out_png,
                                     size_t* out_len);

/* Releases a buffer returned through mailrail_litehtml_render. */
void mailrail_litehtml_free_png(unsigned char* png);

#ifdef __cplusplus
}
#endif

#endif /* MAILRAIL_LITEHTML_H */
