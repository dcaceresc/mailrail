#include "mailrail_litehtml.h"

#include <cairo.h>
#include <litehtml.h>

#include <cstdlib>
#include <cstring>
#include <exception>
#include <new>
#include <string>
#include <vector>

#include "container_cairo_pango.h"

namespace
{

// mailrail_container borrows litehtml's cairo/pango container and blocks the
// only things that would leave the process: images and external stylesheets.
class mailrail_container final : public container_cairo_pango
{
public:
	mailrail_container(int width, int height) : m_width(width), m_height(height) {}

	void load_image(const char*, const char*, bool) override {}
	void set_caption(const char*) override {}
	void set_base_url(const char*) override {}
	void on_anchor_click(const char*, const litehtml::element::ptr&) override {}
	void on_mouse_event(const litehtml::element::ptr&, litehtml::mouse_event) override {}
	void set_cursor(const char*) override {}
	void import_css(litehtml::string&, const litehtml::string&, litehtml::string&) override {}

	void get_viewport(litehtml::position& viewport) const override
	{
		viewport.x      = 0;
		viewport.y      = 0;
		viewport.width  = m_width;
		viewport.height = m_height;
	}

	const char* get_default_font_name() const override { return "sans-serif"; }

	cairo_surface_t* get_image(const std::string&) override { return nullptr; }

	double get_screen_dpi() const override { return 96.0; }
	int get_screen_width() const override { return m_width; }
	int get_screen_height() const override { return m_height; }

private:
	int m_width;
	int m_height;
};

cairo_status_t collect_png_bytes(void* closure, const unsigned char* data, unsigned int length)
{
	auto& out = *static_cast<std::vector<unsigned char>*>(closure);
	out.insert(out.end(), data, data + length);
	return CAIRO_STATUS_SUCCESS;
}

// The message outlives the call in the caller's thread and never leaks into
// another thread that renders at the same time.
const char* fail(const std::string& reason)
{
	static thread_local std::string message;
	message = "mailrail litehtml: " + reason;
	return message.c_str();
}

} // namespace

extern "C" int mailrail_litehtml_available(void)
{
	return 1;
}

extern "C" const char* mailrail_litehtml_version(void)
{
	return "0.10";
}

extern "C" const char* mailrail_litehtml_render(const char* html_utf8,
                                                const char* css_extra,
                                                int width,
                                                int height,
                                                unsigned char** out_png,
                                                size_t* out_len)
{
	if(out_png) *out_png = nullptr;
	if(out_len) *out_len = 0;

	if(!html_utf8) return fail("no document was given");
	if(!out_png || !out_len) return fail("the output arguments are null");
	if(width <= 0 || height <= 0) return fail("the viewport must be positive");

	try
	{
		mailrail_container container(width, height);
		auto doc = litehtml::document::createFromString(html_utf8,
		                                                &container,
		                                                litehtml::master_css,
		                                                css_extra ? css_extra : "");
		if(!doc) return fail("litehtml could not parse the document");

		doc->render(width);

		cairo_surface_t* surface = cairo_image_surface_create(CAIRO_FORMAT_ARGB32, width, height);
		if(!surface) return fail("cairo could not create the image surface");
		if(cairo_surface_status(surface) != CAIRO_STATUS_SUCCESS)
		{
			std::string reason = cairo_status_to_string(cairo_surface_status(surface));
			cairo_surface_destroy(surface);
			return fail(reason);
		}

		cairo_t* cr = cairo_create(surface);
		if(cairo_status(cr) != CAIRO_STATUS_SUCCESS)
		{
			std::string reason = cairo_status_to_string(cairo_status(cr));
			cairo_destroy(cr);
			cairo_surface_destroy(surface);
			return fail(reason);
		}

		// A mail body is opaque: the reference renders are white, not transparent.
		cairo_save(cr);
		cairo_rectangle(cr, 0, 0, width, height);
		cairo_set_source_rgba(cr, 1.0, 1.0, 1.0, 1.0);
		cairo_fill(cr);
		cairo_restore(cr);

		litehtml::position clip(0, 0, width, height);
		doc->draw((litehtml::uint_ptr) cr, 0, 0, &clip);
		cairo_destroy(cr);

		std::vector<unsigned char> png;
		cairo_status_t status = cairo_surface_write_to_png_stream(surface, collect_png_bytes, &png);
		cairo_surface_destroy(surface);
		if(status != CAIRO_STATUS_SUCCESS) return fail(cairo_status_to_string(status));

		unsigned char* buffer = static_cast<unsigned char*>(std::malloc(png.size()));
		if(!buffer) return fail("not enough memory for the PNG image");
		std::memcpy(buffer, png.data(), png.size());

		*out_png = buffer;
		*out_len = png.size();
		return nullptr;
	}
	catch(const std::exception& e)
	{
		return fail(e.what());
	}
	catch(...)
	{
		return fail("unknown native failure");
	}
}

extern "C" void mailrail_litehtml_free_png(unsigned char* png)
{
	std::free(png);
}
