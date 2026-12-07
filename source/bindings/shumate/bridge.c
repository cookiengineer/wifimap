#include <shumate/shumate.h>
#include <math.h>

// Creates a ShumateMap with a vector map source from a MapLibre style JSON.
// Returns NULL and sets error_message on failure.
void *shumateMapNewWithStyle(const char *id, const char *style_json, char **error_message) {
	GError *error = NULL;
	ShumateVectorRenderer *renderer = shumate_vector_renderer_new(id, style_json, &error);
	if (renderer == NULL) {
		if (error != NULL) {
			*error_message = g_strdup(error->message);
			g_error_free(error);
		}
		return NULL;
	}

	// ShumateMap is the bare container; new_simple() adds the map layer.
	ShumateMap *map = shumate_map_new_simple();
	shumate_map_set_map_source(map, SHUMATE_MAP_SOURCE(renderer));
	g_object_unref(renderer);
	return map;
}

void shumateMapSetView(void *map, double latitude, double longitude, double zoom) {
	ShumateViewport *viewport = shumate_map_get_viewport(SHUMATE_MAP(map));
	shumate_viewport_set_zoom_level(viewport, zoom);
	shumate_map_center_on(SHUMATE_MAP(map), latitude, longitude);
}

void shumateMapLocationToWidgetCoords(void *map, void *widget, double latitude, double longitude, double *x, double *y) {
	ShumateViewport *viewport = shumate_map_get_viewport(SHUMATE_MAP(map));
	shumate_viewport_location_to_widget_coords(viewport, GTK_WIDGET(widget), latitude, longitude, x, y);
}

void shumateFreeString(char *value) {
	g_free(value);
}


typedef struct {
	double lat;
	double lon;
	double radius_m;
	double r;
	double g;
	double b;
	double a;
	double line_width;
} WifimapCircle;

typedef struct {
	double lat;
	double lon;
	double r;
	double g;
	double b;
	double a;
	double size;
} WifimapPoint;

typedef struct {
	void *map;
	GPtrArray *circles;
	GPtrArray *points;
	gboolean has_position;
	double position_lat;
	double position_lon;
	double position_radius;
} WifimapOverlayData;

static void wifimap_overlay_free(WifimapOverlayData *data) {
	if (data == NULL) return;
	if (data->circles != NULL) g_ptr_array_free(data->circles, TRUE);
	if (data->points != NULL) g_ptr_array_free(data->points, TRUE);
	g_free(data);
}

static double wifimap_radius_pixels(ShumateViewport *viewport, GtkWidget *widget, double lat, double lon, double radius_m) {
	double x1 = 0, y1 = 0, x2 = 0, y2 = 0;
	shumate_viewport_location_to_widget_coords(viewport, widget, lat, lon, &x1, &y1);
	double lat2 = lat + radius_m / 111320.0;
	shumate_viewport_location_to_widget_coords(viewport, widget, lat2, lon, &x2, &y2);
	double dx = x2 - x1;
	double dy = y2 - y1;
	return sqrt(dx * dx + dy * dy);
}

static void wifimap_overlay_notify(GObject *object, GParamSpec *pspec, gpointer user_data) {
	(void) object;
	(void) pspec;
	gtk_widget_queue_draw(GTK_WIDGET(user_data));
}

static void wifimap_overlay_draw(GtkDrawingArea *area, cairo_t *cr, int width, int height, gpointer pointer) {
	(void) width;
	(void) height;
	WifimapOverlayData *data = (WifimapOverlayData *) pointer;
	if (data == NULL || data->map == NULL) return;
	ShumateViewport *viewport = shumate_map_get_viewport(SHUMATE_MAP(data->map));
	gtk_widget_set_can_target(GTK_WIDGET(area), FALSE);
	cairo_set_antialias(cr, CAIRO_ANTIALIAS_BEST);
	if (g_getenv("WIFIMAP_DEBUG_OVERLAY") != NULL) {
		cairo_set_source_rgba(cr, 1, 0, 0, 0.8);
		cairo_rectangle(cr, 8, 8, 24, 24);
		cairo_fill(cr);
	}

	for (guint index = 0; index < data->circles->len; index++) {
		WifimapCircle *circle = g_ptr_array_index(data->circles, index);
		double x = 0, y = 0;
		shumate_viewport_location_to_widget_coords(viewport, GTK_WIDGET(area), circle->lat, circle->lon, &x, &y);
		double radius = wifimap_radius_pixels(viewport, GTK_WIDGET(area), circle->lat, circle->lon, circle->radius_m);
		if (radius < 2) radius = 2;
		cairo_set_source_rgba(cr, circle->r, circle->g, circle->b, circle->a * 0.15);
		cairo_arc(cr, x, y, radius, 0, 2 * G_PI);
		cairo_fill(cr);
		cairo_set_source_rgba(cr, circle->r, circle->g, circle->b, circle->a);
		cairo_set_line_width(cr, circle->line_width > 0 ? circle->line_width : 1.5);
		cairo_arc(cr, x, y, radius, 0, 2 * G_PI);
		cairo_stroke(cr);
	}

	for (guint index = 0; index < data->points->len; index++) {
		WifimapPoint *point = g_ptr_array_index(data->points, index);
		double x = 0, y = 0;
		shumate_viewport_location_to_widget_coords(viewport, GTK_WIDGET(area), point->lat, point->lon, &x, &y);
		double radius = point->size / 2.0;
		if (radius < 1) radius = 1;
		cairo_set_source_rgba(cr, point->r, point->g, point->b, point->a);
		cairo_arc(cr, x, y, radius, 0, 2 * G_PI);
		cairo_fill_preserve(cr);
		cairo_set_source_rgba(cr, 1, 1, 1, 0.85);
		cairo_set_line_width(cr, 1.0);
		cairo_stroke(cr);
	}

	if (data->has_position) {
		double x = 0, y = 0;
		shumate_viewport_location_to_widget_coords(viewport, GTK_WIDGET(area), data->position_lat, data->position_lon, &x, &y);
		double radius = wifimap_radius_pixels(viewport, GTK_WIDGET(area), data->position_lat, data->position_lon, data->position_radius);
		if (radius < 4) radius = 4;
		cairo_set_source_rgba(cr, 0.15, 0.55, 1.0, 0.18);
		cairo_arc(cr, x, y, radius, 0, 2 * G_PI);
		cairo_fill(cr);
		cairo_set_source_rgba(cr, 0.15, 0.55, 1.0, 0.95);
		cairo_set_line_width(cr, 2.0);
		cairo_arc(cr, x, y, radius, 0, 2 * G_PI);
		cairo_stroke(cr);
		cairo_set_source_rgba(cr, 1, 1, 1, 1);
		cairo_arc(cr, x, y, 5.0, 0, 2 * G_PI);
		cairo_fill_preserve(cr);
		cairo_set_source_rgba(cr, 0.15, 0.55, 1.0, 1);
		cairo_set_line_width(cr, 2.0);
		cairo_stroke(cr);
	}
}

void *gtk4MapOverlayNew(void *map) {
	WifimapOverlayData *data = g_new0(WifimapOverlayData, 1);
	data->map = map;
	data->circles = g_ptr_array_new_with_free_func(g_free);
	data->points = g_ptr_array_new_with_free_func(g_free);

	GtkWidget *area = gtk_drawing_area_new();
	gtk_widget_set_can_target(area, FALSE);
	gtk_widget_set_hexpand(area, TRUE);
	gtk_widget_set_vexpand(area, TRUE);
	gtk_widget_set_halign(area, GTK_ALIGN_FILL);
	gtk_widget_set_valign(area, GTK_ALIGN_FILL);
	gtk_drawing_area_set_draw_func(GTK_DRAWING_AREA(area), wifimap_overlay_draw, data, (GDestroyNotify) wifimap_overlay_free);

	ShumateViewport *viewport = shumate_map_get_viewport(SHUMATE_MAP(map));
	g_signal_connect(viewport, "notify", G_CALLBACK(wifimap_overlay_notify), area);
	g_object_set_data(G_OBJECT(area), "wifimap-overlay", data);
	return area;
}

static WifimapOverlayData *wifimap_overlay_data(GtkWidget *area) {
	// The draw data is owned by the drawing area; retrieving it via a custom
	// property is awkward, so keep a side pointer on the overlay object.
	return (WifimapOverlayData *) g_object_get_data(G_OBJECT(area), "wifimap-overlay");
}

void gtk4MapOverlayAddCircle(void *overlay, double lat, double lon, double radius_m,
		double r, double g, double b, double a, double line_width) {
	WifimapOverlayData *data = wifimap_overlay_data(GTK_WIDGET(overlay));
	if (data == NULL) return;
	WifimapCircle *circle = g_new0(WifimapCircle, 1);
	circle->lat = lat;
	circle->lon = lon;
	circle->radius_m = radius_m;
	circle->r = r;
	circle->g = g;
	circle->b = b;
	circle->a = a;
	circle->line_width = line_width;
	g_ptr_array_add(data->circles, circle);
	gtk_widget_queue_draw(GTK_WIDGET(overlay));
}

void gtk4MapOverlayAddPoint(void *overlay, double lat, double lon,
		double r, double g, double b, double a, double size) {
	WifimapOverlayData *data = wifimap_overlay_data(GTK_WIDGET(overlay));
	if (data == NULL) return;
	WifimapPoint *point = g_new0(WifimapPoint, 1);
	point->lat = lat;
	point->lon = lon;
	point->r = r;
	point->g = g;
	point->b = b;
	point->a = a;
	point->size = size;
	g_ptr_array_add(data->points, point);
	gtk_widget_queue_draw(GTK_WIDGET(overlay));
}

void gtk4MapOverlayClearContent(void *overlay) {
	WifimapOverlayData *data = wifimap_overlay_data(GTK_WIDGET(overlay));
	if (data == NULL) return;
	g_ptr_array_set_size(data->circles, 0);
	g_ptr_array_set_size(data->points, 0);
	gtk_widget_queue_draw(GTK_WIDGET(overlay));
}

void gtk4MapOverlaySetPosition(void *overlay, int has_position, double lat, double lon, double radius_m) {
	WifimapOverlayData *data = wifimap_overlay_data(GTK_WIDGET(overlay));
	if (data == NULL) return;
	data->has_position = has_position ? TRUE : FALSE;
	data->position_lat = lat;
	data->position_lon = lon;
	data->position_radius = radius_m;
	gtk_widget_queue_draw(GTK_WIDGET(overlay));
}
