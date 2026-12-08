#include <gtk/gtk.h>
#include <stdint.h>

extern void goBridgeVoid(uintptr_t data);
extern void goBridgeListBoxRowActivated(uintptr_t data, void *row);
extern int goBridgeBool3Uint(uintptr_t data, unsigned int a, unsigned int b, unsigned int c);
extern int goBridgeBool(uintptr_t data);
extern void goBridgeDouble(uintptr_t data, double val);
extern void goBridgeFileDialogPath(uintptr_t data, char *path, char *errorMsg);
extern void goBridgeFileDialogPaths(uintptr_t data, char *paths, char *errorMsg);
extern void goBridgeRelease(uintptr_t data);

static void _bridge_signal_destroy(gpointer data, GClosure *closure) {
	(void)closure;
	goBridgeRelease((uintptr_t)data);
}

static void _bridge_void(GtkWidget *widget, gpointer data) {
	goBridgeVoid((uintptr_t)data);
}

static void _bridge_app_activate(GtkApplication *app, gpointer data) {
	goBridgeVoid((uintptr_t)data);
}

static void _bridge_listbox_row_activated(GtkListBox *box, GtkListBoxRow *row, gpointer data) {
	goBridgeListBoxRowActivated((uintptr_t)data, (void *)row);
}

static gboolean _bridge_key_pressed(GtkEventControllerKey *ctrl, unsigned int keyval,
		unsigned int keycode, GdkModifierType state, gpointer data) {
	return goBridgeBool3Uint((uintptr_t)data, keyval, keycode, (unsigned int)state);
}

static gboolean _bridge_close_request(GtkWindow *win, gpointer data) {
	return goBridgeBool((uintptr_t)data);
}

static void _bridge_scale_value_changed(GtkRange *range, gpointer data) {
	goBridgeDouble((uintptr_t)data, gtk_range_get_value(range));
}

static void _bridge_notify(GObject *obj, GParamSpec *pspec, gpointer data) {
	goBridgeVoid((uintptr_t)data);
}

static void _bridge_spin_value_changed(GtkSpinButton *spin, gpointer data) {
	goBridgeDouble((uintptr_t)data, gtk_spin_button_get_value(spin));
}

static void _bridge_file_dialog_callback(GObject *source, GAsyncResult *result, gpointer data) {
	GError *error = NULL;
	GFile *file = gtk_file_dialog_open_finish(GTK_FILE_DIALOG(source), result, &error);
	char *path = NULL;
	if (file) {
		path = g_file_get_path(file);
		g_object_unref(file);
	}
	goBridgeFileDialogPath((uintptr_t)data, path, error ? error->message : NULL);
	if (error) g_error_free(error);
	if (path) g_free(path);
}

static void _bridge_file_dialog_multiple_callback(GObject *source, GAsyncResult *result, gpointer data) {
	GError *error = NULL;
	GListModel *files = gtk_file_dialog_open_multiple_finish(GTK_FILE_DIALOG(source), result, &error);
	char *paths = NULL;
	if (files) {
		GString *buffer = g_string_new(NULL);
		guint count = g_list_model_get_n_items(files);
		for (guint index = 0; index < count; index++) {
			GFile *file = g_list_model_get_item(files, index);
			char *path = file ? g_file_get_path(file) : NULL;
			if (path) {
				if (buffer->len > 0) g_string_append_c(buffer, '\n');
				g_string_append(buffer, path);
				g_free(path);
			}
			if (file) g_object_unref(file);
		}
		paths = g_string_free(buffer, FALSE);
		g_object_unref(files);
	}
	goBridgeFileDialogPaths((uintptr_t)data, paths, error ? error->message : NULL);
	if (error) g_error_free(error);
	if (paths) g_free(paths);
}

static void _bridge_folder_dialog_callback(GObject *source, GAsyncResult *result, gpointer data) {
	GError *error = NULL;
	GFile *file = gtk_file_dialog_select_folder_finish(GTK_FILE_DIALOG(source), result, &error);
	char *path = NULL;
	if (file) {
		path = g_file_get_path(file);
		g_object_unref(file);
	}
	goBridgeFileDialogPath((uintptr_t)data, path, error ? error->message : NULL);
	if (error) g_error_free(error);
	if (path) g_free(path);
}

void connectGSignal(void *instance, const char *signal, int handlerType, uintptr_t handle) {
	GCallback cb = NULL;
	switch (handlerType) {
	case 0: cb = G_CALLBACK(_bridge_void); break;
	case 1: cb = G_CALLBACK(_bridge_app_activate); break;
	case 2: cb = G_CALLBACK(_bridge_listbox_row_activated); break;
	case 3: cb = G_CALLBACK(_bridge_key_pressed); break;
	case 4: cb = G_CALLBACK(_bridge_close_request); break;
	case 5: cb = G_CALLBACK(_bridge_scale_value_changed); break;
	case 6: cb = G_CALLBACK(_bridge_notify); break;
	case 7: cb = G_CALLBACK(_bridge_spin_value_changed); break;
	}
	if (cb) {
		g_signal_connect_data(instance, signal, cb, (gpointer)(uintptr_t)handle, _bridge_signal_destroy, 0);
	}
}

void *gtk4Init(void) { gtk_init(); return NULL; }

void *gtk4AppNew(const char *id) { return gtk_application_new(id, G_APPLICATION_DEFAULT_FLAGS); }
int gtk4AppRun(void *app, int argc, char **argv) { return g_application_run(G_APPLICATION(app), argc, argv); }
void gtk4AppQuit(void *app) { g_application_quit(G_APPLICATION(app)); }
void gtk4AppAddWindow(void *app, void *win) { gtk_application_add_window((GtkApplication*)app, (GtkWindow*)win); }

void *gtk4WindowNew(void) { return gtk_window_new(); }
void *gtk4AppWindowNew(void *app) { return gtk_application_window_new((GtkApplication*)app); }
void gtk4WindowSetTitle(void *win, const char *title) { gtk_window_set_title((GtkWindow*)win, title); }
void gtk4WindowSetDefaultSize(void *win, int w, int h) { gtk_window_set_default_size((GtkWindow*)win, w, h); }
void gtk4WindowSetChild(void *win, void *child) { gtk_window_set_child((GtkWindow*)win, (GtkWidget*)child); }
void gtk4WindowSetTitlebar(void *win, void *bar) { gtk_window_set_titlebar((GtkWindow*)win, (GtkWidget*)bar); }
void gtk4WindowPresent(void *win) { gtk_window_present((GtkWindow*)win); }
void gtk4WindowClose(void *win) { gtk_window_close((GtkWindow*)win); }
void gtk4WindowDestroy(void *win) { gtk_window_destroy((GtkWindow*)win); }

void *gtk4HeaderBarNew(void) { return gtk_header_bar_new(); }
void gtk4HeaderBarSetTitleWidget(void *bar, void *w) { gtk_header_bar_set_title_widget((GtkHeaderBar*)bar, (GtkWidget*)w); }
void gtk4HeaderBarPackStart(void *bar, void *w) { gtk_header_bar_pack_start((GtkHeaderBar*)bar, (GtkWidget*)w); }
void gtk4HeaderBarPackEnd(void *bar, void *w) { gtk_header_bar_pack_end((GtkHeaderBar*)bar, (GtkWidget*)w); }
void gtk4HeaderBarSetShowTitleButtons(void *bar, int show) { gtk_header_bar_set_show_title_buttons((GtkHeaderBar*)bar, show); }

void *gtk4BoxNew(int orientation, int spacing) { return gtk_box_new(orientation, spacing); }
void gtk4BoxAppend(void *box, void *child) { gtk_box_append((GtkBox*)box, (GtkWidget*)child); }
void gtk4BoxPrepend(void *box, void *child) { gtk_box_prepend((GtkBox*)box, (GtkWidget*)child); }
void gtk4BoxRemove(void *box, void *child) { gtk_box_remove((GtkBox*)box, (GtkWidget*)child); }
void gtk4BoxSetSpacing(void *box, int spacing) { gtk_box_set_spacing((GtkBox*)box, spacing); }
void gtk4BoxSetHomogeneous(void *box, int v) { gtk_box_set_homogeneous((GtkBox*)box, v); }

void *gtk4ButtonNew(void) { return gtk_button_new(); }
void *gtk4ButtonNewWithLabel(const char *label) { return gtk_button_new_with_label(label); }
void gtk4ButtonSetLabel(void *btn, const char *label) { gtk_button_set_label((GtkButton*)btn, label); }
void gtk4ButtonSetIconName(void *btn, const char *icon) { gtk_button_set_icon_name((GtkButton*)btn, icon); }
void gtk4ButtonSetChild(void *btn, void *child) { gtk_button_set_child((GtkButton*)btn, (GtkWidget*)child); }

void *gtk4LabelNew(const char *text) { return gtk_label_new(text); }
void gtk4LabelSetText(void *lbl, const char *text) { gtk_label_set_text((GtkLabel*)lbl, text); }
void gtk4LabelSetMarkup(void *lbl, const char *markup) { gtk_label_set_markup((GtkLabel*)lbl, markup); }
void gtk4LabelSetWrap(void *lbl, int v) { gtk_label_set_wrap((GtkLabel*)lbl, v); }
void gtk4LabelSetMaxWidthChars(void *lbl, int chars) { gtk_label_set_max_width_chars((GtkLabel*)lbl, chars); }
void gtk4LabelSetXAlign(void *lbl, float a) { gtk_label_set_xalign((GtkLabel*)lbl, a); }
const char *gtk4LabelGetText(void *lbl) { return gtk_label_get_text((GtkLabel*)lbl); }

void *gtk4ImageNewFromIconName(const char *name) { return gtk_image_new_from_icon_name(name); }
void *gtk4ImageNewFromFile(const char *path) { return gtk_image_new_from_file(path); }
void gtk4ImageSetIconName(void *img, const char *name) { gtk_image_set_from_icon_name((GtkImage*)img, name); }
void gtk4ImageSetPixelSize(void *img, int size) { gtk_image_set_pixel_size((GtkImage*)img, size); }

void *gtk4StackNew(void) { return gtk_stack_new(); }
void *gtk4StackAddTitled(void *s, void *child, const char *name, const char *title) {
	return gtk_stack_add_titled((GtkStack*)s, (GtkWidget*)child, name, title);
}
void gtk4StackSetVisibleChildName(void *s, const char *name) { gtk_stack_set_visible_child_name((GtkStack*)s, name); }
void gtk4StackRemove(void *s, void *child) { gtk_stack_remove((GtkStack*)s, (GtkWidget*)child); }
const char *gtk4StackGetVisibleChildName(void *s) { return gtk_stack_get_visible_child_name((GtkStack*)s); }
void *gtk4StackGetChildByName(void *s, const char *name) { return gtk_stack_get_child_by_name((GtkStack*)s, name); }
void gtk4StackSetTransitionType(void *s, int t) { gtk_stack_set_transition_type((GtkStack*)s, t); }
void gtk4StackSetTransitionDuration(void *s, unsigned int d) { gtk_stack_set_transition_duration((GtkStack*)s, d); }
void gtk4StackSetVHomogeneous(void *s, int v) { gtk_stack_set_vhomogeneous((GtkStack*)s, v); }
void *gtk4StackGetPage(void *s, void *child) { return gtk_stack_get_page((GtkStack*)s, (GtkWidget*)child); }
void gtk4StackPageSetTitle(void *page, const char *title) { gtk_stack_page_set_title((GtkStackPage*)page, title); }
void gtk4StackPageSetIconName(void *page, const char *name) { gtk_stack_page_set_icon_name((GtkStackPage*)page, name); }
void gtk4StackPageSetVisible(void *page, int v) { gtk_stack_page_set_visible((GtkStackPage*)page, v); }

void *gtk4ListBoxNew(void) { return gtk_list_box_new(); }
void gtk4ListBoxAppend(void *lb, void *row) { gtk_list_box_append((GtkListBox*)lb, (GtkWidget*)row); }
void gtk4ListBoxRemove(void *lb, void *row) { gtk_list_box_remove((GtkListBox*)lb, (GtkWidget*)row); }
void gtk4ListBoxSelectRow(void *lb, void *row) { gtk_list_box_select_row((GtkListBox*)lb, (GtkListBoxRow*)row); }
void *gtk4ListBoxGetSelectedRow(void *lb) { return gtk_list_box_get_selected_row((GtkListBox*)lb); }
void gtk4ListBoxSetSelectionMode(void *lb, int mode) { gtk_list_box_set_selection_mode((GtkListBox*)lb, mode); }

void *gtk4ListBoxRowNew(void) { return gtk_list_box_row_new(); }
void gtk4ListBoxRowSetChild(void *row, void *child) { gtk_list_box_row_set_child((GtkListBoxRow*)row, (GtkWidget*)child); }
int gtk4ListBoxRowGetIndex(void *row) { return gtk_list_box_row_get_index((GtkListBoxRow*)row); }

void *gtk4ScrolledWindowNew(void) { return gtk_scrolled_window_new(); }
void gtk4ScrolledWindowSetChild(void *sw, void *child) { gtk_scrolled_window_set_child((GtkScrolledWindow*)sw, (GtkWidget*)child); }
void gtk4ScrolledWindowSetPolicy(void *sw, int h, int v) { gtk_scrolled_window_set_policy((GtkScrolledWindow*)sw, h, v); }

void *gtk4PanedNew(int orientation) { return gtk_paned_new((GtkOrientation)orientation); }
void gtk4PanedSetStartChild(void *paned, void *child) { gtk_paned_set_start_child((GtkPaned*)paned, (GtkWidget*)child); }
void gtk4PanedSetEndChild(void *paned, void *child) { gtk_paned_set_end_child((GtkPaned*)paned, (GtkWidget*)child); }
void gtk4PanedSetPosition(void *paned, int position) { gtk_paned_set_position((GtkPaned*)paned, position); }
void gtk4PanedSetResizeStartChild(void *paned, int resize) { gtk_paned_set_resize_start_child((GtkPaned*)paned, resize); }
void gtk4PanedSetResizeEndChild(void *paned, int resize) { gtk_paned_set_resize_end_child((GtkPaned*)paned, resize); }
void gtk4PanedSetShrinkStartChild(void *paned, int shrink) { gtk_paned_set_shrink_start_child((GtkPaned*)paned, shrink); }
void gtk4PanedSetShrinkEndChild(void *paned, int shrink) { gtk_paned_set_shrink_end_child((GtkPaned*)paned, shrink); }

void *gtk4ScaleNew(int orientation) {
	GtkAdjustment *adj = gtk_adjustment_new(0, 0, 100, 1, 10, 0);
	GtkWidget *w = gtk_scale_new(orientation, adj);
	gtk_scale_set_draw_value((GtkScale*)w, FALSE);
	return w;
}
void *gtk4ScaleNewWithRange(int orientation, double min, double max, double step) {
	GtkAdjustment *adj = gtk_adjustment_new(min, min, max, step, step*10, 0);
	GtkWidget *w = gtk_scale_new(orientation, adj);
	gtk_scale_set_draw_value((GtkScale*)w, FALSE);
	return w;
}
double gtk4ScaleGetValue(void *s) { return gtk_range_get_value((GtkRange*)s); }
void gtk4ScaleSetValue(void *s, double v) { gtk_range_set_value((GtkRange*)s, v); }
void gtk4ScaleSetRange(void *s, double min, double max) {
	GtkAdjustment *adj = gtk_range_get_adjustment((GtkRange*)s);
	gtk_adjustment_set_lower(adj, min);
	gtk_adjustment_set_upper(adj, max);
}

void *gtk4SwitchNew(void) { return gtk_switch_new(); }
void gtk4SwitchSetActive(void *sw, int v) { gtk_switch_set_active((GtkSwitch*)sw, v); }
int gtk4SwitchGetActive(void *sw) { return gtk_switch_get_active((GtkSwitch*)sw); }

void *gtk4EntryNew(void) { return gtk_entry_new(); }
void gtk4EntrySetText(void *e, const char *text) { gtk_entry_buffer_set_text(gtk_entry_get_buffer((GtkEntry*)e), text, -1); }
const char *gtk4EntryGetText(void *e) { return gtk_entry_buffer_get_text(gtk_entry_get_buffer((GtkEntry*)e)); }
void gtk4EntrySetPlaceholder(void *e, const char *text) { gtk_entry_set_placeholder_text((GtkEntry*)e, text); }
void gtk4EntrySetVisibility(void *e, int v) { gtk_entry_set_visibility((GtkEntry*)e, v); }
int gtk4EntryGetVisibility(void *e) { return gtk_entry_get_visibility((GtkEntry*)e); }

void *gtk4CssProviderNew(void) { return gtk_css_provider_new(); }
void gtk4CssLoadFromString(void *css, const char *data) { gtk_css_provider_load_from_string((GtkCssProvider*)css, data); }
void gtk4CssApplyToDisplay(void *css, unsigned int priority) {
	gtk_style_context_add_provider_for_display(gdk_display_get_default(), (GtkStyleProvider*)css, priority);
}

void *gtk4SpinnerNew(void) { return gtk_spinner_new(); }
void gtk4SpinnerStart(void *s) { gtk_spinner_start((GtkSpinner*)s); }
void gtk4SpinnerStop(void *s) { gtk_spinner_stop((GtkSpinner*)s); }

void *gtk4LevelBarNew(void) { return gtk_level_bar_new(); }
void gtk4LevelBarSetValue(void *lb, double v) { gtk_level_bar_set_value((GtkLevelBar*)lb, v); }

void *gtk4ControllerKeyNew(void) { return gtk_event_controller_key_new(); }
void gtk4WidgetAddController(void *w, void *ctrl) { gtk_widget_add_controller((GtkWidget*)w, (GtkEventController*)ctrl); }

void gtk4WidgetShow(void *w) { gtk_widget_set_visible((GtkWidget*)w, TRUE); }
void gtk4WidgetHide(void *w) { gtk_widget_set_visible((GtkWidget*)w, FALSE); }
void gtk4WidgetSetSensitive(void *w, int v) { gtk_widget_set_sensitive((GtkWidget*)w, v); }
void gtk4WidgetSetSizeRequest(void *w, int width, int height) { gtk_widget_set_size_request((GtkWidget*)w, width, height); }
int gtk4WidgetGetWidth(void *w) { return gtk_widget_get_width((GtkWidget*)w); }
int gtk4WidgetGetHeight(void *w) { return gtk_widget_get_height((GtkWidget*)w); }
void gtk4WidgetSetHExpand(void *w, int v) { gtk_widget_set_hexpand((GtkWidget*)w, v); }
void gtk4WidgetSetVExpand(void *w, int v) { gtk_widget_set_vexpand((GtkWidget*)w, v); }
void gtk4WidgetSetHAlign(void *w, int a) { gtk_widget_set_halign((GtkWidget*)w, a); }
void gtk4WidgetSetVAlign(void *w, int a) { gtk_widget_set_valign((GtkWidget*)w, a); }
void gtk4WidgetSetMarginStart(void *w, int m) { gtk_widget_set_margin_start((GtkWidget*)w, m); }
void gtk4WidgetSetMarginEnd(void *w, int m) { gtk_widget_set_margin_end((GtkWidget*)w, m); }
void gtk4WidgetSetMarginTop(void *w, int m) { gtk_widget_set_margin_top((GtkWidget*)w, m); }
void gtk4WidgetSetMarginBottom(void *w, int m) { gtk_widget_set_margin_bottom((GtkWidget*)w, m); }
void gtk4WidgetAddCssClass(void *w, const char *c) { gtk_widget_add_css_class((GtkWidget*)w, c); }
void gtk4WidgetSetName(void *w, const char *n) { gtk_widget_set_name((GtkWidget*)w, n); }
void gtk4WidgetSetTooltip(void *w, const char *t) { gtk_widget_set_tooltip_text((GtkWidget*)w, t); }

void gtk4SetDarkTheme(int dark) {
	GtkSettings *settings = gtk_settings_get_default();
	g_object_set(settings, "gtk-application-prefer-dark-theme", dark ? TRUE : FALSE, NULL);
}

int gtk4GetDarkTheme(void) {
	GtkSettings *settings = gtk_settings_get_default();
	gboolean dark = FALSE;
	g_object_get(settings, "gtk-application-prefer-dark-theme", &dark, NULL);
	return dark;
}

void gtk4SetThemeName(const char *name) {
	GtkSettings *settings = gtk_settings_get_default();
	g_object_set(settings, "gtk-theme-name", name, NULL);
}

void gtk4SetIconThemeName(const char *name) {
	GtkSettings *settings = gtk_settings_get_default();
	g_object_set(settings, "gtk-icon-theme-name", name, NULL);
}

void *gtk4ComboBoxTextNew(void) { return gtk_combo_box_text_new(); }
void *gtk4ComboBoxTextNewWithEntry(void) { return gtk_combo_box_text_new_with_entry(); }
void gtk4ComboBoxTextAppend(void *cb, const char *id, const char *text) { gtk_combo_box_text_append((GtkComboBoxText*)cb, id, text); }
void gtk4ComboBoxTextSetActive(void *cb, int idx) { gtk_combo_box_set_active((GtkComboBox*)cb, idx); }
int gtk4ComboBoxTextGetActive(void *cb) { return gtk_combo_box_get_active((GtkComboBox*)cb); }
const char *gtk4ComboBoxTextGetActiveId(void *cb) { return gtk_combo_box_get_active_id((GtkComboBox*)cb); }
char *gtk4ComboBoxTextGetActiveText(void *cb) { return gtk_combo_box_text_get_active_text((GtkComboBoxText*)cb); }
void gtk4ComboBoxTextRemoveAll(void *cb) { gtk_combo_box_text_remove_all((GtkComboBoxText*)cb); }

void *gtk4CheckButtonNew(void) { return gtk_check_button_new(); }
void *gtk4CheckButtonNewWithLabel(const char *label) { return gtk_check_button_new_with_label(label); }
void gtk4CheckButtonSetActive(void *cb, int v) { gtk_check_button_set_active((GtkCheckButton*)cb, v); }
int gtk4CheckButtonGetActive(void *cb) { return gtk_check_button_get_active((GtkCheckButton*)cb); }

void *gtk4SpinButtonNew(double min, double max, double step) {
	GtkAdjustment *adj = gtk_adjustment_new(0, min, max, step, step*10, 0);
	return gtk_spin_button_new(adj, step, 0);
}
void gtk4SpinButtonSetValue(void *sb, double v) { gtk_spin_button_set_value((GtkSpinButton*)sb, v); }
double gtk4SpinButtonGetValue(void *sb) { return gtk_spin_button_get_value((GtkSpinButton*)sb); }
void gtk4SpinButtonSetText(void *sb, const char *text) { gtk_editable_set_text(GTK_EDITABLE(sb), text); }

void *gtk4GridNew(void) { return gtk_grid_new(); }
void gtk4GridAttach(void *g, void *child, int col, int row, int w, int h) {
	gtk_grid_attach((GtkGrid*)g, (GtkWidget*)child, col, row, w, h);
}
void gtk4GridSetColumnHomogeneous(void *g, int v) { gtk_grid_set_column_homogeneous((GtkGrid*)g, v); }
void gtk4GridSetRowSpacing(void *g, unsigned int s) { gtk_grid_set_row_spacing((GtkGrid*)g, s); }
void gtk4GridSetColumnSpacing(void *g, unsigned int s) { gtk_grid_set_column_spacing((GtkGrid*)g, s); }

void gtk4WindowSetModal(void *win, int modal) { gtk_window_set_modal((GtkWindow*)win, modal); }
void gtk4WindowSetTransientFor(void *win, void *parent) { gtk_window_set_transient_for((GtkWindow*)win, (GtkWindow*)parent); }

extern void goBridgeIdle(uintptr_t data);

static int _bridge_idle(gpointer data) {
	goBridgeIdle((uintptr_t)data);
	return 0;
}

static void _bridge_idle_destroy(gpointer data) {
	goBridgeRelease((uintptr_t)data);
}

unsigned int gtk4IdleAdd(uintptr_t data) {
	return g_idle_add_full(G_PRIORITY_DEFAULT, _bridge_idle, (gpointer)(uintptr_t)data, _bridge_idle_destroy);
}

static gboolean _bridge_timeout(gpointer data) {
	goBridgeVoid((uintptr_t)data);
	return G_SOURCE_CONTINUE;
}

static void _bridge_timeout_destroy(gpointer data) {
	goBridgeRelease((uintptr_t)data);
}

unsigned int gtk4TimeoutAdd(unsigned int interval, uintptr_t data) {
	return g_timeout_add_full(G_PRIORITY_DEFAULT, interval, _bridge_timeout, (gpointer)(uintptr_t)data, _bridge_timeout_destroy);
}

void gtk4TimeoutRemove(unsigned int identifier) {
	g_source_remove(identifier);
}

void *gtk4StackSwitcherNew(void) { return gtk_stack_switcher_new(); }
void gtk4StackSwitcherSetStack(void *sw, void *stack) { gtk_stack_switcher_set_stack((GtkStackSwitcher*)sw, (GtkStack*)stack); }
void *gtk4WindowGetTransientFor(void *win) { return gtk_window_get_transient_for((GtkWindow*)win); }

void *gtk4FileDialogNew(void) { return gtk_file_dialog_new(); }
void gtk4FileDialogSetTitle(void *dialog, const char *title) {
	gtk_file_dialog_set_title(GTK_FILE_DIALOG(dialog), title);
}
void gtk4FileDialogSetAcceptLabel(void *dialog, const char *label) {
	gtk_file_dialog_set_accept_label(GTK_FILE_DIALOG(dialog), label);
}
void gtk4FileDialogOpen(void *dialog, void *parent, uintptr_t handle) {
	gtk_file_dialog_open(GTK_FILE_DIALOG(dialog), GTK_WINDOW(parent), NULL,
		_bridge_file_dialog_callback, (gpointer)(uintptr_t)handle);
}
void gtk4FileDialogOpenMultiple(void *dialog, void *parent, uintptr_t handle) {
	gtk_file_dialog_open_multiple(GTK_FILE_DIALOG(dialog), GTK_WINDOW(parent), NULL,
		_bridge_file_dialog_multiple_callback, (gpointer)(uintptr_t)handle);
}
void gtk4FileDialogSelectFolder(void *dialog, void *parent, uintptr_t handle) {
	gtk_file_dialog_select_folder(GTK_FILE_DIALOG(dialog), GTK_WINDOW(parent), NULL,
		_bridge_folder_dialog_callback, (gpointer)(uintptr_t)handle);
}
void gtk4FileDialogSetDefaultFilter(void *dialog, void *filter) {
	gtk_file_dialog_set_default_filter(GTK_FILE_DIALOG(dialog), GTK_FILE_FILTER(filter));
}

void *gtk4FileFilterNew(void) { return gtk_file_filter_new(); }
void gtk4FileFilterAddMimeType(void *filter, const char *mime) {
	gtk_file_filter_add_mime_type(GTK_FILE_FILTER(filter), mime);
}
void gtk4FileFilterAddPattern(void *filter, const char *pattern) {
	gtk_file_filter_add_pattern(GTK_FILE_FILTER(filter), pattern);
}
void gtk4FileFilterSetName(void *filter, const char *name) {
	gtk_file_filter_set_name(GTK_FILE_FILTER(filter), name);
}

void *gtk4ProgressBarNew(void) { return gtk_progress_bar_new(); }
void gtk4ProgressBarSetFraction(void *bar, double fraction) {
	gtk_progress_bar_set_fraction((GtkProgressBar*)bar, fraction);
}
void gtk4ProgressBarSetShowText(void *bar, int show) {
	gtk_progress_bar_set_show_text((GtkProgressBar*)bar, show ? TRUE : FALSE);
}
void gtk4ProgressBarSetText(void *bar, const char *text) {
	gtk_progress_bar_set_text((GtkProgressBar*)bar, text);
}
void gtk4ProgressBarPulse(void *bar) {
	gtk_progress_bar_pulse((GtkProgressBar*)bar);
}

void *gtk4TextViewNew(void) {
	GtkWidget *view = gtk_text_view_new();
	gtk_text_view_set_wrap_mode(GTK_TEXT_VIEW(view), GTK_WRAP_WORD_CHAR);
	gtk_text_view_set_monospace(GTK_TEXT_VIEW(view), TRUE);
	return view;
}
void gtk4TextViewSetText(void *view, const char *text) {
	GtkTextBuffer *buf = gtk_text_view_get_buffer(GTK_TEXT_VIEW(view));
	gtk_text_buffer_set_text(buf, text, -1);
}
char *gtk4TextViewGetText(void *view) {
	GtkTextBuffer *buf = gtk_text_view_get_buffer(GTK_TEXT_VIEW(view));
	GtkTextIter start, end;
	gtk_text_buffer_get_bounds(buf, &start, &end);
	return gtk_text_buffer_get_text(buf, &start, &end, FALSE);
}
void gtk4TextViewSetEditable(void *view, int editable) {
	gtk_text_view_set_editable(GTK_TEXT_VIEW(view), editable);
}

void *gtk4FlowBoxNew(void) { return gtk_flow_box_new(); }
void gtk4FlowBoxInsert(void *box, void *child, int pos) {
	gtk_flow_box_insert(GTK_FLOW_BOX(box), GTK_WIDGET(child), pos);
}
void gtk4FlowBoxRemove(void *box, void *child) {
	gtk_flow_box_remove(GTK_FLOW_BOX(box), GTK_WIDGET(child));
}
void gtk4FlowBoxSetSelectionMode(void *box, int mode) {
	gtk_flow_box_set_selection_mode(GTK_FLOW_BOX(box), mode);
}
void gtk4FlowBoxSetMaxChildrenPerLine(void *box, guint n) {
	gtk_flow_box_set_max_children_per_line(GTK_FLOW_BOX(box), n);
}
void gtk4FlowBoxSetRowSpacing(void *box, guint s) {
	gtk_flow_box_set_row_spacing(GTK_FLOW_BOX(box), s);
}
void gtk4FlowBoxSetColumnSpacing(void *box, guint s) {
	gtk_flow_box_set_column_spacing(GTK_FLOW_BOX(box), s);
}

/* ------------------------------------------------------------------------- */
/* Reusable virtualized table                                                */
/* ------------------------------------------------------------------------- */

extern void goBridgeInt(uintptr_t data, int value);

static GtkTreeView *table_view(void *table) {
	return GTK_TREE_VIEW(g_object_get_data(G_OBJECT(table), "procexp-tree-view"));
}

static GtkListStore *table_store(void *table) {
	return GTK_LIST_STORE(g_object_get_data(G_OBJECT(table), "procexp-store"));
}

static void table_handle_destroy(gpointer data) {
	if (data) {
		goBridgeRelease((uintptr_t)data);
	}
}

static void table_column_clicked(GtkTreeViewColumn *column, gpointer data) {
	void *table = data;
	uintptr_t handle = (uintptr_t)g_object_get_data(G_OBJECT(table), "procexp-column-handle");
	int index = GPOINTER_TO_INT(g_object_get_data(G_OBJECT(column), "procexp-column-index"));
	if (handle) {
		goBridgeInt(handle, index);
	}
}

static void table_row_activated(GtkTreeView *view, GtkTreePath *path, GtkTreeViewColumn *column, gpointer data) {
	(void)view;
	(void)column;
	void *table = data;
	uintptr_t handle = (uintptr_t)g_object_get_data(G_OBJECT(table), "procexp-row-handle");
	if (!handle) {
		return;
	}
	int *indices = gtk_tree_path_get_indices(path);
	if (indices) {
		goBridgeInt(handle, indices[gtk_tree_path_get_depth(path) - 1]);
	}
}

void *gtk4TableNew(void) {
	GtkWidget *scrolled = gtk_scrolled_window_new();
	gtk_scrolled_window_set_policy(GTK_SCROLLED_WINDOW(scrolled), GTK_POLICY_AUTOMATIC, GTK_POLICY_AUTOMATIC);
	GtkWidget *view = gtk_tree_view_new();
	gtk_tree_view_set_enable_search(GTK_TREE_VIEW(view), FALSE);
	gtk_tree_view_set_grid_lines(GTK_TREE_VIEW(view), GTK_TREE_VIEW_GRID_LINES_HORIZONTAL);
	gtk_tree_view_set_headers_visible(GTK_TREE_VIEW(view), TRUE);
	gtk_tree_view_set_headers_clickable(GTK_TREE_VIEW(view), TRUE);
	gtk_tree_view_set_reorderable(GTK_TREE_VIEW(view), TRUE);
	gtk_scrolled_window_set_child(GTK_SCROLLED_WINDOW(scrolled), view);
	g_object_set_data(G_OBJECT(scrolled), "procexp-tree-view", view);
	return scrolled;
}

void gtk4TableSetColumns(void *table, int count, const char **titles, const int *widths, const int *rightAligned) {
	GtkTreeView *view = table_view(table);
	GList *existing = gtk_tree_view_get_columns(view);
	for (GList *item = existing; item != NULL; item = item->next) {
		gtk_tree_view_remove_column(view, GTK_TREE_VIEW_COLUMN(item->data));
	}
	g_list_free(existing);

	GType *types = g_new0(GType, count > 0 ? count : 1);
	for (int index = 0; index < count; index++) {
		types[index] = G_TYPE_STRING;
	}
	GtkListStore *store = gtk_list_store_newv(count, types);
	g_free(types);
	gtk_tree_view_set_model(view, GTK_TREE_MODEL(store));
	g_object_set_data(G_OBJECT(table), "procexp-store", store);
	g_object_unref(store);

	for (int index = 0; index < count; index++) {
		GtkCellRenderer *renderer = gtk_cell_renderer_text_new();
		g_object_set(renderer, "xpad", 4, "ypad", 2, NULL);
		if (rightAligned && rightAligned[index]) {
			g_object_set(renderer, "xalign", 1.0, NULL);
		}
		GtkTreeViewColumn *column = gtk_tree_view_column_new_with_attributes(titles[index], renderer, "text", index, NULL);
		gtk_tree_view_column_set_resizable(column, TRUE);
		gtk_tree_view_column_set_clickable(column, TRUE);
		gtk_tree_view_column_set_min_width(column, widths ? widths[index] : 80);
		gtk_tree_view_column_set_sizing(column, GTK_TREE_VIEW_COLUMN_FIXED);
		gtk_tree_view_column_set_expand(column, FALSE);
		if (rightAligned && rightAligned[index]) {
			gtk_tree_view_column_set_alignment(column, 1.0);
		}
		gtk_tree_view_append_column(view, column);
		g_object_set_data(G_OBJECT(column), "procexp-column-index", GINT_TO_POINTER(index));
		uintptr_t handle = (uintptr_t)g_object_get_data(G_OBJECT(table), "procexp-column-handle");
		if (handle) {
			g_signal_connect(column, "clicked", G_CALLBACK(table_column_clicked), table);
		}
	}
}

typedef struct {
	GtkScrolledWindow *scrolled;
	double offset;
} TableScrollRestore;

static gboolean table_restore_scroll(gpointer data) {
	TableScrollRestore *restore = data;
	GtkAdjustment *adjustment = gtk_scrolled_window_get_vadjustment(restore->scrolled);
	if (adjustment) {
		gtk_adjustment_set_value(adjustment, restore->offset);
	}
	g_object_unref(restore->scrolled);
	g_free(restore);
	return G_SOURCE_REMOVE;
}

static void table_set_row_values(GtkListStore *store, GtkTreeIter *iterator, int columnCount, int *columns, const char **values) {
	GValue *rowValues = g_new0(GValue, columnCount > 0 ? columnCount : 1);
	for (int column = 0; column < columnCount; column++) {
		g_value_init(&rowValues[column], G_TYPE_STRING);
		const char *value = values[column];
		g_value_set_string(&rowValues[column], value ? value : "");
	}
	gtk_list_store_set_valuesv(store, iterator, columns, rowValues, columnCount);
	for (int column = 0; column < columnCount; column++) {
		g_value_unset(&rowValues[column]);
	}
	g_free(rowValues);
}

void gtk4TableSetRows(void *table, int columnCount, int rowCount, const char **values) {
	GtkListStore *store = table_store(table);
	if (!store) {
		return;
	}
	GtkScrolledWindow *scrolled = GTK_SCROLLED_WINDOW(table);
	GtkAdjustment *adjustment = gtk_scrolled_window_get_vadjustment(scrolled);
	double scrollOffset = adjustment ? gtk_adjustment_get_value(adjustment) : 0;

	int *columns = g_new0(int, columnCount > 0 ? columnCount : 1);
	for (int index = 0; index < columnCount; index++) {
		columns[index] = index;
	}

	GtkTreeModel *model = GTK_TREE_MODEL(store);
	int existingRows = gtk_tree_model_iter_n_children(model, NULL);
	int existingColumns = gtk_tree_model_get_n_columns(model);
	if (existingRows == rowCount && existingColumns == columnCount) {
		// Updating in place avoids clearing the model, which would reset the
		// vertical adjustment and make wheel scrolling jump on every refresh.
		GtkTreeIter iterator;
		gboolean valid = gtk_tree_model_get_iter_first(model, &iterator);
		for (int row = 0; row < rowCount && valid; row++) {
			table_set_row_values(store, &iterator, columnCount, columns, values + row * columnCount);
			valid = gtk_tree_model_iter_next(model, &iterator);
		}
	} else {
		gtk_list_store_clear(store);
		for (int row = 0; row < rowCount; row++) {
			GtkTreeIter iterator;
			gtk_list_store_append(store, &iterator);
			table_set_row_values(store, &iterator, columnCount, columns, values + row * columnCount);
		}
		if (adjustment) {
			gtk_adjustment_set_value(adjustment, scrollOffset);
			// The adjustment upper bound may update only after the next layout,
			// so restore once more after the current main-loop iteration.
			TableScrollRestore *restore = g_new0(TableScrollRestore, 1);
			restore->scrolled = g_object_ref(scrolled);
			restore->offset = scrollOffset;
			g_idle_add(table_restore_scroll, restore);
		}
	}

	if (adjustment && existingRows == rowCount && existingColumns == columnCount) {
		gtk_adjustment_set_value(adjustment, scrollOffset);
	}
	g_free(columns);
}

void gtk4TableOnColumnClicked(void *table, uintptr_t handle) {
	g_object_set_data_full(G_OBJECT(table), "procexp-column-handle", (gpointer)handle, table_handle_destroy);
	GtkTreeView *view = table_view(table);
	GList *columns = gtk_tree_view_get_columns(view);
	for (GList *item = columns; item != NULL; item = item->next) {
		g_signal_connect(GTK_TREE_VIEW_COLUMN(item->data), "clicked", G_CALLBACK(table_column_clicked), table);
	}
	g_list_free(columns);
}

void gtk4TableOnRowActivated(void *table, uintptr_t handle) {
	g_object_set_data_full(G_OBJECT(table), "procexp-row-handle", (gpointer)handle, table_handle_destroy);
	GtkTreeView *view = table_view(table);
	g_signal_connect(view, "row-activated", G_CALLBACK(table_row_activated), table);
}

int gtk4TableGetSelectedRow(void *table) {
	GtkTreeView *view = table_view(table);
	GtkTreeSelection *selection = gtk_tree_view_get_selection(view);
	GtkTreeModel *model = NULL;
	GtkTreeIter iterator;
	if (!gtk_tree_selection_get_selected(selection, &model, &iterator)) {
		return -1;
	}
	GtkTreePath *path = gtk_tree_model_get_path(model, &iterator);
	if (!path) {
		return -1;
	}
	int *indices = gtk_tree_path_get_indices(path);
	int result = indices ? indices[0] : -1;
	gtk_tree_path_free(path);
	return result;
}

void gtk4TableSetSelectedRow(void *table, int index) {
	if (index < 0) {
		return;
	}
	GtkTreeView *view = table_view(table);
	GtkTreePath *path = gtk_tree_path_new_from_indices(index, -1);
	gtk_tree_view_set_cursor(view, path, NULL, FALSE);
	// Deliberately do not scroll to the restored selection. Rebuilding rows
	// every second must not pull the viewport back to the selected process
	// while the user is scrolling.
	gtk_tree_path_free(path);
}

int gtk4TableGetScrollOffset(void *table) {
	GtkScrolledWindow *scrolled = GTK_SCROLLED_WINDOW(table);
	GtkAdjustment *adjustment = gtk_scrolled_window_get_vadjustment(scrolled);
	return adjustment ? (int)gtk_adjustment_get_value(adjustment) : 0;
}

void gtk4TableSetScrollOffset(void *table, int offset) {
	GtkScrolledWindow *scrolled = GTK_SCROLLED_WINDOW(table);
	GtkAdjustment *adjustment = gtk_scrolled_window_get_vadjustment(scrolled);
	if (adjustment) {
		gtk_adjustment_set_value(adjustment, offset);
	}
}

void gtk4TableSetSortIndicator(void *table, int activeColumn, int ascending) {
	GtkTreeView *view = table_view(table);
	GList *columns = gtk_tree_view_get_columns(view);
	for (GList *item = columns; item != NULL; item = item->next) {
		GtkTreeViewColumn *column = GTK_TREE_VIEW_COLUMN(item->data);
		int index = GPOINTER_TO_INT(g_object_get_data(G_OBJECT(column), "procexp-column-index"));
		gtk_tree_view_column_set_sort_indicator(column, index == activeColumn);
		if (index == activeColumn) {
			gtk_tree_view_column_set_sort_order(column, ascending ? GTK_SORT_ASCENDING : GTK_SORT_DESCENDING);
		}
	}
	g_list_free(columns);
}

/* ------------------------------------------------------------------------- */
/* Small Cairo charts                                                        */
/* ------------------------------------------------------------------------- */

typedef struct {
	double *series[3];
	int counts[3];
	double maximum;
	char *title;
	char *subtitle;
	char *valueText;
} GraphData;

typedef struct {
	double *values;
	char **labels;
	int count;
	char *title;
	char *valueText;
} BarChartData;

static void graph_data_free(gpointer pointer) {
	GraphData *data = pointer;
	if (!data) return;
	for (int index = 0; index < 3; index++) g_free(data->series[index]);
	g_free(data->title);
	g_free(data->subtitle);
	g_free(data->valueText);
	g_free(data);
}

static void bar_data_free(gpointer pointer) {
	BarChartData *data = pointer;
	if (!data) return;
	g_free(data->values);
	if (data->labels) {
		for (int index = 0; index < data->count; index++) g_free(data->labels[index]);
		g_free(data->labels);
	}
	g_free(data->title);
	g_free(data->valueText);
	g_free(data);
}

static void draw_graph(GtkDrawingArea *area, cairo_t *cr, int width, int height, gpointer pointer) {
	(void)area;
	GraphData *data = pointer;
	if (!data || width <= 2 || height <= 2) return;
	cairo_set_source_rgba(cr, 0.08, 0.08, 0.09, 1.0);
	cairo_rectangle(cr, 0, 0, width, height);
	cairo_fill(cr);
	cairo_set_line_width(cr, 1.0);
	cairo_set_source_rgba(cr, 1, 1, 1, 0.10);
	for (int step = 1; step < 4; step++) {
		double y = height * step / 4.0;
		cairo_move_to(cr, 0, y);
		cairo_line_to(cr, width, y);
	}
	for (int step = 1; step < 4; step++) {
		double x = width * step / 4.0;
		cairo_move_to(cr, x, 0);
		cairo_line_to(cr, x, height);
	}
	cairo_stroke(cr);
	double maximum = data->maximum > 0 ? data->maximum : 1.0;
	double colors[3][3] = {{0.24, 0.86, 0.45}, {0.95, 0.45, 0.32}, {0.38, 0.68, 0.98}};
	for (int series = 0; series < 3; series++) {
		if (data->counts[series] < 2) continue;
		cairo_set_source_rgba(cr, colors[series][0], colors[series][1], colors[series][2], 0.95);
		cairo_set_line_width(cr, 1.5);
		for (int index = 0; index < data->counts[series]; index++) {
			double value = data->series[series][index];
			if (value < 0) value = 0;
			if (value > maximum) value = maximum;
			double x = width * index / (double)(data->counts[series] - 1);
			double y = height - (value / maximum) * (height - 4) - 2;
			if (index == 0) cairo_move_to(cr, x, y); else cairo_line_to(cr, x, y);
		}
		cairo_stroke(cr);
	}
	if (data->title) {
		cairo_set_source_rgba(cr, 0.9, 0.9, 0.9, 0.9);
		cairo_select_font_face(cr, "Sans", CAIRO_FONT_SLANT_NORMAL, CAIRO_FONT_WEIGHT_NORMAL);
		cairo_set_font_size(cr, 11);
		cairo_move_to(cr, 8, 16);
		cairo_show_text(cr, data->title);
	}
	if (data->valueText) {
		cairo_set_source_rgba(cr, 0.85, 0.95, 0.85, 1.0);
		cairo_select_font_face(cr, "Sans", CAIRO_FONT_SLANT_NORMAL, CAIRO_FONT_WEIGHT_NORMAL);
		cairo_set_font_size(cr, 10);
		cairo_text_extents_t extents;
		cairo_text_extents(cr, data->valueText, &extents);
		double x = width - extents.width - 8;
		if (x < 8) x = 8;
		cairo_move_to(cr, x, 15);
		cairo_show_text(cr, data->valueText);
	}
}

void *gtk4HistoryGraphNew(void) {
	GraphData *data = g_new0(GraphData, 1);
	data->maximum = 100;
	GtkWidget *area = gtk_drawing_area_new();
	gtk_widget_set_size_request(area, 240, 90);
	g_object_set_data_full(G_OBJECT(area), "procexp-graph-data", data, graph_data_free);
	gtk_drawing_area_set_draw_func(GTK_DRAWING_AREA(area), draw_graph, data, NULL);
	return area;
}

void gtk4HistoryGraphSetSeries(void *graph, int series, const double *values, int count) {
	if (!graph || series < 0 || series > 2) return;
	GraphData *data = g_object_get_data(G_OBJECT(graph), "procexp-graph-data");
	if (!data) {
		data = g_new0(GraphData, 1);
		data->maximum = 100;
		g_object_set_data_full(G_OBJECT(graph), "procexp-graph-data", data, graph_data_free);
		gtk_drawing_area_set_draw_func(GTK_DRAWING_AREA(graph), draw_graph, data, NULL);
	}
	g_free(data->series[series]);
	data->series[series] = g_new0(double, count > 0 ? count : 1);
	for (int index = 0; index < count; index++) data->series[series][index] = values[index];
	data->counts[series] = count;
	gtk_widget_queue_draw(GTK_WIDGET(graph));
}

void gtk4HistoryGraphSetMax(void *graph, double maximum) {
	GraphData *data = g_object_get_data(G_OBJECT(graph), "procexp-graph-data");
	if (!data) return;
	data->maximum = maximum;
	gtk_widget_queue_draw(GTK_WIDGET(graph));
}

void gtk4HistoryGraphSetTitle(void *graph, const char *title) {
	GraphData *data = g_object_get_data(G_OBJECT(graph), "procexp-graph-data");
	if (!data) return;
	g_free(data->title);
	data->title = g_strdup(title);
	gtk_widget_queue_draw(GTK_WIDGET(graph));
}

void gtk4HistoryGraphSetValueText(void *graph, const char *text) {
	GraphData *data = g_object_get_data(G_OBJECT(graph), "procexp-graph-data");
	if (!data) return;
	g_free(data->valueText);
	data->valueText = g_strdup(text ? text : "");
	gtk_widget_queue_draw(GTK_WIDGET(graph));
}

static void draw_bar_chart(GtkDrawingArea *area, cairo_t *cr, int width, int height, gpointer pointer) {
	(void)area;
	BarChartData *data = pointer;
	if (!data || width <= 2 || height <= 2) return;
	cairo_set_source_rgba(cr, 0.08, 0.08, 0.09, 1.0);
	cairo_rectangle(cr, 0, 0, width, height);
	cairo_fill(cr);
	double maximum = 1;
	for (int index = 0; index < data->count; index++) if (data->values[index] > maximum) maximum = data->values[index];
	int rows = data->count > 0 ? data->count : 1;
	double topMargin = data->valueText ? 20.0 : 4.0;
	double rowHeight = (height - topMargin - 4.0) / rows;
	cairo_select_font_face(cr, "Sans", CAIRO_FONT_SLANT_NORMAL, CAIRO_FONT_WEIGHT_NORMAL);
	cairo_set_font_size(cr, 10);
	for (int index = 0; index < data->count; index++) {
		double y = topMargin + index * rowHeight;
		double barWidth = (width - 150) * (data->values[index] / maximum);
		if (barWidth < 0) barWidth = 0;
		cairo_set_source_rgba(cr, 0.24, 0.86, 0.45, 0.8);
		cairo_rectangle(cr, 140, y + 2, barWidth, rowHeight - 4);
		cairo_fill(cr);
		cairo_set_source_rgba(cr, 0.85, 0.85, 0.85, 1.0);
		cairo_move_to(cr, 4, y + rowHeight - 5);
		cairo_show_text(cr, data->labels[index]);
	}
	if (data->valueText) {
		cairo_set_source_rgba(cr, 0.85, 0.95, 0.85, 1.0);
		cairo_set_font_size(cr, 10);
		cairo_text_extents_t extents;
		cairo_text_extents(cr, data->valueText, &extents);
		double x = width - extents.width - 8;
		if (x < 8) x = 8;
		cairo_move_to(cr, x, 15);
		cairo_show_text(cr, data->valueText);
	}
}

void *gtk4BarChartNew(void) {
	BarChartData *data = g_new0(BarChartData, 1);
	GtkWidget *area = gtk_drawing_area_new();
	gtk_widget_set_size_request(area, 360, 220);
	g_object_set_data_full(G_OBJECT(area), "procexp-bar-data", data, bar_data_free);
	gtk_drawing_area_set_draw_func(GTK_DRAWING_AREA(area), draw_bar_chart, data, NULL);
	return area;
}

void gtk4BarChartSetValueText(void *chart, const char *text) {
	BarChartData *data = g_object_get_data(G_OBJECT(chart), "procexp-bar-data");
	if (!data) return;
	g_free(data->valueText);
	data->valueText = g_strdup(text ? text : "");
	gtk_widget_queue_draw(GTK_WIDGET(chart));
}

void gtk4BarChartSetData(void *chart, int count, const char **labels, const double *values) {
	BarChartData *data = g_object_get_data(G_OBJECT(chart), "procexp-bar-data");
	if (!data) return;
	g_free(data->values);
	if (data->labels) {
		for (int index = 0; index < data->count; index++) g_free(data->labels[index]);
		g_free(data->labels);
	}
	data->values = g_new0(double, count > 0 ? count : 1);
	data->labels = g_new0(char*, count > 0 ? count : 1);
	for (int index = 0; index < count; index++) {
		data->values[index] = values[index];
		data->labels[index] = g_strdup(labels[index]);
	}
	data->count = count;
	gtk_widget_set_size_request(GTK_WIDGET(chart), 360, 20 + count * 24);
	gtk_widget_queue_draw(GTK_WIDGET(chart));
}

void *gtk4OverlayNew(void) {
	return gtk_overlay_new();
}

void gtk4OverlaySetChild(void *overlay, void *child) {
	gtk_overlay_set_child(GTK_OVERLAY(overlay), GTK_WIDGET(child));
}

void gtk4OverlayAddOverlay(void *overlay, void *child) {
	gtk_overlay_add_overlay(GTK_OVERLAY(overlay), GTK_WIDGET(child));
}

void gtk4WidgetSetCanTarget(void *widget, int value) {
	gtk_widget_set_can_target(GTK_WIDGET(widget), value ? TRUE : FALSE);
}

void gtk4WidgetGrabFocus(void *widget) {
	gtk_widget_grab_focus(GTK_WIDGET(widget));
}
