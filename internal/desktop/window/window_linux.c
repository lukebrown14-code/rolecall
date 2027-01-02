//go:build linux && !nogui

#include "window_linux.h"
#include "_cgo_export.h"

#include <gio/gio.h>
#include <gtk/gtk.h>
#include <webkit/webkit.h>

#define ROLECALL_PORTAL_BUS_NAME "org.freedesktop.portal.Desktop"
#define ROLECALL_PORTAL_OBJ_PATH "/org/freedesktop/portal/desktop"
#define ROLECALL_PORTAL_SETTINGS_IFACE "org.freedesktop.portal.Settings"
#define ROLECALL_PORTAL_APPEARANCE_NS "org.freedesktop.appearance"
#define ROLECALL_PORTAL_COLOR_SCHEME_KEY "color-scheme"

enum {
    ROLECALL_PORTAL_SCHEME_NO_PREFERENCE = 0,
    ROLECALL_PORTAL_SCHEME_PREFER_DARK = 1,
    ROLECALL_PORTAL_SCHEME_PREFER_LIGHT = 2
};

struct rolecall_app_state {
    gint refcount;
    char *app_id;
    char *title;
    char *url;
    int width;
    int height;
    int min_width;
    int min_height;
    uintptr_t handle;

    GMutex mu;
    GtkApplication *app;
    GtkWindow *window;
    WebKitWebView *web_view;
    int appearance;
    gboolean running;
    gboolean quit_requested;

    /* Main-thread only: folder dialogs that have not closed yet. */
    int folder_dialogs;

    /* Main-thread only: XDG Desktop Portal color-scheme tracking for "system" mode. */
    guint portal_color_scheme;
    gboolean portal_known;
    GDBusProxy *portal_proxy;
    gulong portal_signal_id;
    GCancellable *portal_cancel;
};

static void rolecall_state_ref(rolecall_app_state *state) {
    if (state != NULL) {
        g_atomic_int_inc(&state->refcount);
    }
}

static void rolecall_state_unref(rolecall_app_state *state) {
    if (state == NULL) {
        return;
    }
    if (g_atomic_int_dec_and_test(&state->refcount)) {
        g_mutex_clear(&state->mu);
        g_free(state->app_id);
        g_free(state->title);
        g_free(state->url);
        g_free(state);
    }
}

static void rolecall_state_unref_cb(gpointer data) {
    rolecall_state_unref((rolecall_app_state *)data);
}

int rolecall_has_display(void) {
    return gtk_init_check() ? 1 : 0;
}

rolecall_app_state *rolecall_state_new(const rolecall_window_config *cfg) {
    rolecall_app_state *state = g_new0(rolecall_app_state, 1);
    state->refcount = 1;
    state->app_id = g_strdup(cfg->app_id);
    state->title = g_strdup(cfg->title);
    state->url = g_strdup(cfg->url);
    state->width = cfg->width;
    state->height = cfg->height;
    state->min_width = cfg->min_width;
    state->min_height = cfg->min_height;
    state->appearance = cfg->appearance;
    state->handle = cfg->handle;
    g_mutex_init(&state->mu);
    return state;
}

static gboolean extract_portal_uint32(GVariant *variant, guint *out) {
    if (variant == NULL || out == NULL) {
        return FALSE;
    }
    GVariant *cur = g_variant_ref(variant);
    for (int depth = 0; depth < 4 && g_variant_is_of_type(cur, G_VARIANT_TYPE_VARIANT); depth++) {
        GVariant *inner = g_variant_get_variant(cur);
        g_variant_unref(cur);
        cur = inner;
    }
    gboolean ok = g_variant_is_of_type(cur, G_VARIANT_TYPE_UINT32);
    if (ok) {
        *out = (guint)g_variant_get_uint32(cur);
    }
    g_variant_unref(cur);
    return ok;
}

static void set_gtk_color_scheme(GtkSettings *settings, gboolean force, gboolean dark) {
    if (settings == NULL) {
        return;
    }
    if (!force) {
        gtk_settings_reset_property(settings, "gtk-application-prefer-dark-theme");
#if GTK_CHECK_VERSION(4, 20, 0)
        if (g_object_class_find_property(G_OBJECT_GET_CLASS(settings), "gtk-interface-color-scheme") != NULL) {
            gtk_settings_reset_property(settings, "gtk-interface-color-scheme");
        }
#endif
        return;
    }
    g_object_set(settings, "gtk-application-prefer-dark-theme", dark, NULL);
#if GTK_CHECK_VERSION(4, 20, 0)
    if (g_object_class_find_property(G_OBJECT_GET_CLASS(settings), "gtk-interface-color-scheme") != NULL) {
        GtkInterfaceColorScheme scheme = dark
            ? GTK_INTERFACE_COLOR_SCHEME_DARK
            : GTK_INTERFACE_COLOR_SCHEME_LIGHT;
        g_object_set(settings, "gtk-interface-color-scheme", scheme, NULL);
    }
#endif
}

static void apply_appearance_main(rolecall_app_state *state) {
    if (state == NULL) {
        return;
    }
    g_mutex_lock(&state->mu);
    int mode = state->appearance;
    g_mutex_unlock(&state->mu);

    GtkSettings *settings = gtk_settings_get_default();
    if (settings == NULL) {
        return;
    }
    switch (mode) {
    case ROLECALL_APPEARANCE_DARK:
        set_gtk_color_scheme(settings, TRUE, TRUE);
        break;
    case ROLECALL_APPEARANCE_LIGHT:
        set_gtk_color_scheme(settings, TRUE, FALSE);
        break;
    default:
        if (state->portal_known && state->portal_color_scheme == ROLECALL_PORTAL_SCHEME_PREFER_DARK) {
            set_gtk_color_scheme(settings, TRUE, TRUE);
        } else if (state->portal_known && state->portal_color_scheme == ROLECALL_PORTAL_SCHEME_PREFER_LIGHT) {
            set_gtk_color_scheme(settings, TRUE, FALSE);
        } else {
            set_gtk_color_scheme(settings, FALSE, FALSE);
        }
        break;
    }
}

static void on_portal_signal(
    GDBusProxy *proxy,
    const gchar *sender_name,
    const gchar *signal_name,
    GVariant *parameters,
    gpointer user_data)
{
    (void)proxy;
    (void)sender_name;
    rolecall_app_state *state = (rolecall_app_state *)user_data;
    if (signal_name == NULL || g_strcmp0(signal_name, "SettingChanged") != 0) {
        return;
    }
    if (parameters == NULL || !g_variant_is_of_type(parameters, G_VARIANT_TYPE("(ssv)"))) {
        return;
    }
    const gchar *ns = NULL;
    const gchar *key = NULL;
    GVariant *val = NULL;
    g_variant_get(parameters, "(&s&sv)", &ns, &key, &val);
    if (g_strcmp0(ns, ROLECALL_PORTAL_APPEARANCE_NS) == 0 &&
        g_strcmp0(key, ROLECALL_PORTAL_COLOR_SCHEME_KEY) == 0) {
        guint scheme = ROLECALL_PORTAL_SCHEME_NO_PREFERENCE;
        if (extract_portal_uint32(val, &scheme)) {
            state->portal_known = TRUE;
            state->portal_color_scheme = scheme;
            apply_appearance_main(state);
        }
    }
    if (val != NULL) {
        g_variant_unref(val);
    }
}

static void on_portal_read_done(GObject *source, GAsyncResult *res, gpointer user_data) {
    rolecall_app_state *state = (rolecall_app_state *)user_data;
    GError *err = NULL;
    GVariant *result = g_dbus_proxy_call_finish(G_DBUS_PROXY(source), res, &err);
    if (result == NULL) {
        if (err != NULL) {
            g_error_free(err);
        }
        rolecall_state_unref(state);
        return;
    }

    g_mutex_lock(&state->mu);
    gboolean running = state->running;
    g_mutex_unlock(&state->mu);
    if (running && g_variant_is_of_type(result, G_VARIANT_TYPE_TUPLE) && g_variant_n_children(result) >= 1) {
        GVariant *child = g_variant_get_child_value(result, 0);
        guint scheme = ROLECALL_PORTAL_SCHEME_NO_PREFERENCE;
        if (extract_portal_uint32(child, &scheme)) {
            state->portal_known = TRUE;
            state->portal_color_scheme = scheme;
            apply_appearance_main(state);
        }
        g_variant_unref(child);
    }
    g_variant_unref(result);
    rolecall_state_unref(state);
}

static void on_portal_proxy_ready(GObject *source, GAsyncResult *res, gpointer user_data) {
    (void)source;
    rolecall_app_state *state = (rolecall_app_state *)user_data;
    GError *err = NULL;
    GDBusProxy *proxy = g_dbus_proxy_new_for_bus_finish(res, &err);
    if (proxy == NULL) {
        if (err != NULL) {
            g_error_free(err);
        }
        rolecall_state_unref(state);
        return;
    }

    g_mutex_lock(&state->mu);
    gboolean running = state->running;
    g_mutex_unlock(&state->mu);
    if (!running || state->portal_cancel == NULL || g_cancellable_is_cancelled(state->portal_cancel)) {
        g_object_unref(proxy);
        rolecall_state_unref(state);
        return;
    }

    state->portal_proxy = proxy;
    state->portal_signal_id = g_signal_connect(
        proxy, "g-signal", G_CALLBACK(on_portal_signal), state);

    rolecall_state_ref(state);
    g_dbus_proxy_call(
        proxy,
        "Read",
        g_variant_new("(ss)", ROLECALL_PORTAL_APPEARANCE_NS, ROLECALL_PORTAL_COLOR_SCHEME_KEY),
        G_DBUS_CALL_FLAGS_NONE,
        -1,
        state->portal_cancel,
        on_portal_read_done,
        state);

    rolecall_state_unref(state);
}

static void start_portal_watch(rolecall_app_state *state) {
    if (state == NULL || state->portal_cancel != NULL) {
        return;
    }
    state->portal_cancel = g_cancellable_new();
    rolecall_state_ref(state);
    g_dbus_proxy_new_for_bus(
        G_BUS_TYPE_SESSION,
        G_DBUS_PROXY_FLAGS_DO_NOT_LOAD_PROPERTIES,
        NULL,
        ROLECALL_PORTAL_BUS_NAME,
        ROLECALL_PORTAL_OBJ_PATH,
        ROLECALL_PORTAL_SETTINGS_IFACE,
        state->portal_cancel,
        on_portal_proxy_ready,
        state);
}

static void stop_portal_watch(rolecall_app_state *state) {
    if (state == NULL) {
        return;
    }
    if (state->portal_cancel != NULL) {
        g_cancellable_cancel(state->portal_cancel);
        g_object_unref(state->portal_cancel);
        state->portal_cancel = NULL;
    }
    if (state->portal_proxy != NULL) {
        if (state->portal_signal_id != 0) {
            g_signal_handler_disconnect(state->portal_proxy, state->portal_signal_id);
            state->portal_signal_id = 0;
        }
        g_object_unref(state->portal_proxy);
        state->portal_proxy = NULL;
    }
}

static gboolean apply_appearance_idle(gpointer data) {
    rolecall_app_state *state = (rolecall_app_state *)data;
    g_mutex_lock(&state->mu);
    gboolean running = state->running;
    g_mutex_unlock(&state->mu);
    if (running) {
        apply_appearance_main(state);
    }
    return G_SOURCE_REMOVE;
}

int rolecall_set_appearance(rolecall_app_state *state, int mode) {
    if (state == NULL) {
        return 0;
    }
    g_mutex_lock(&state->mu);
    state->appearance = mode;
    gboolean ok = state->running;
    if (ok) {
        rolecall_state_ref(state);
        g_idle_add_full(G_PRIORITY_DEFAULT_IDLE, apply_appearance_idle, state, rolecall_state_unref_cb);
    }
    g_mutex_unlock(&state->mu);
    return ok ? 1 : 0;
}

void rolecall_state_free(rolecall_app_state *state) {
    rolecall_state_unref(state);
}

#if GTK_CHECK_VERSION(4, 10, 0)
static void on_uri_launched(GObject *source, GAsyncResult *res, gpointer user_data) {
    char *uri = (char *)user_data;
    GError *err = NULL;
    gboolean ok = gtk_uri_launcher_launch_finish(GTK_URI_LAUNCHER(source), res, &err);
    if (!ok) {
        if (err != NULL) {
            g_error_free(err);
        }
        rolecallOpenExternalFallback(uri);
    }
    g_free(uri);
}
#endif

static void open_external_uri(rolecall_app_state *state, const char *uri) {
    if (uri == NULL || uri[0] == '\0') {
        return;
    }
    if (rolecallOpenExternal(state->handle, (char *)uri) != 0) {
        return;
    }
#if GTK_CHECK_VERSION(4, 10, 0)
    g_mutex_lock(&state->mu);
    GtkWindow *win = state->window != NULL ? GTK_WINDOW(g_object_ref(state->window)) : NULL;
    g_mutex_unlock(&state->mu);

    GtkUriLauncher *launcher = gtk_uri_launcher_new(uri);
    gtk_uri_launcher_launch(launcher, win, NULL, on_uri_launched, g_strdup(uri));
    g_object_unref(launcher);
    if (win != NULL) {
        g_object_unref(win);
    }
#else
    rolecallOpenExternalFallback((char *)uri);
#endif
}

/* The app opens no script dialogs. One from a page could cover a native question and, once
 * closed, uncover it under a click. Leaving the page stays allowed. */
static gboolean on_script_dialog(WebKitWebView *web_view, WebKitScriptDialog *dialog, gpointer user_data) {
    (void)web_view;
    (void)user_data;
    if (webkit_script_dialog_get_dialog_type(dialog) == WEBKIT_SCRIPT_DIALOG_BEFORE_UNLOAD_CONFIRM) {
        webkit_script_dialog_confirm_set_confirmed(dialog, TRUE);
    }
    return TRUE;
}

/* The app never prints. */
static gboolean on_print(WebKitWebView *web_view, WebKitPrintOperation *operation, gpointer user_data) {
    (void)web_view;
    (void)operation;
    (void)user_data;
    return TRUE;
}

/* A file chooser opened now would cover the Editor question. Otherwise WebKit opens its own. */
static gboolean on_run_file_chooser(WebKitWebView *web_view, WebKitFileChooserRequest *request, gpointer user_data) {
    (void)web_view;
    (void)user_data;
    if (!rolecallQuestionOpen()) {
        return FALSE;
    }
    webkit_file_chooser_request_cancel(request);
    return TRUE;
}

/* The app has no colour fields. */
static gboolean on_run_color_chooser(WebKitWebView *web_view, WebKitColorChooserRequest *request, gpointer user_data) {
    (void)web_view;
    (void)user_data;
    webkit_color_chooser_request_cancel(request);
    return TRUE;
}

static gboolean on_decide_policy(
    WebKitWebView *web_view,
    WebKitPolicyDecision *decision,
    WebKitPolicyDecisionType decision_type,
    gpointer user_data)
{
    (void)web_view;
    rolecall_app_state *state = (rolecall_app_state *)user_data;

    if (decision_type == WEBKIT_POLICY_DECISION_TYPE_NAVIGATION_ACTION ||
        decision_type == WEBKIT_POLICY_DECISION_TYPE_NEW_WINDOW_ACTION) {
        WebKitNavigationPolicyDecision *nav_decision = WEBKIT_NAVIGATION_POLICY_DECISION(decision);
        WebKitNavigationAction *action = webkit_navigation_policy_decision_get_navigation_action(nav_decision);
        WebKitURIRequest *request = action != NULL ? webkit_navigation_action_get_request(action) : NULL;
        const char *uri = request != NULL ? webkit_uri_request_get_uri(request) : NULL;

        int verdict = rolecallClassifyNavigation(state->handle, (char *)uri);
        if (decision_type == WEBKIT_POLICY_DECISION_TYPE_NEW_WINDOW_ACTION) {
            webkit_policy_decision_ignore(decision);
            if (verdict == ROLECALL_NAV_OPEN_EXTERNAL) {
                open_external_uri(state, uri);
            }
            return TRUE;
        }

        if (verdict == ROLECALL_NAV_ALLOW) {
            webkit_policy_decision_use(decision);
            return TRUE;
        }
        webkit_policy_decision_ignore(decision);
        if (verdict == ROLECALL_NAV_OPEN_EXTERNAL) {
            open_external_uri(state, uri);
        }
        return TRUE;
    }

    if (decision_type == WEBKIT_POLICY_DECISION_TYPE_RESPONSE) {
        WebKitResponsePolicyDecision *resp_decision = WEBKIT_RESPONSE_POLICY_DECISION(decision);
        WebKitURIRequest *request = webkit_response_policy_decision_get_request(resp_decision);
        const char *uri = request != NULL ? webkit_uri_request_get_uri(request) : NULL;
        if (rolecallClassifyNavigation(state->handle, (char *)uri) != ROLECALL_NAV_ALLOW) {
            webkit_policy_decision_ignore(decision);
            return TRUE;
        }
        return FALSE;
    }

    return FALSE;
}

static GtkWidget *on_create_web_view(
    WebKitWebView *web_view,
    WebKitNavigationAction *navigation_action,
    gpointer user_data)
{
    (void)web_view;
    rolecall_app_state *state = (rolecall_app_state *)user_data;
    if (navigation_action != NULL) {
        WebKitURIRequest *request = webkit_navigation_action_get_request(navigation_action);
        const char *uri = request != NULL ? webkit_uri_request_get_uri(request) : NULL;
        if (rolecallClassifyNavigation(state->handle, (char *)uri) == ROLECALL_NAV_OPEN_EXTERNAL) {
            open_external_uri(state, uri);
        }
    }
    return NULL;
}

static void on_window_destroy(GtkWidget *widget, gpointer user_data) {
    (void)widget;
    rolecall_app_state *state = (rolecall_app_state *)user_data;
    stop_portal_watch(state);
    g_mutex_lock(&state->mu);
    state->window = NULL;
    state->web_view = NULL;
    g_mutex_unlock(&state->mu);
}

static void on_activate(GtkApplication *app, gpointer user_data) {
    rolecall_app_state *state = (rolecall_app_state *)user_data;

    g_mutex_lock(&state->mu);
    if (state->quit_requested) {
        g_mutex_unlock(&state->mu);
        g_application_quit(G_APPLICATION(app));
        return;
    }
    g_mutex_unlock(&state->mu);

    apply_appearance_main(state);
    start_portal_watch(state);

    GtkWidget *window = gtk_application_window_new(app);
    gtk_window_set_title(GTK_WINDOW(window), state->title);
    gtk_window_set_default_size(GTK_WINDOW(window), state->width, state->height);
    gtk_widget_set_size_request(window, state->min_width, state->min_height);
    g_signal_connect(window, "destroy", G_CALLBACK(on_window_destroy), state);

    /* Localhost pages need no in-memory page/back-forward cache; have the
     * network process free memory early, without process kills (kill_threshold = 0). */
    webkit_web_context_set_cache_model(
        webkit_web_context_get_default(),
        WEBKIT_CACHE_MODEL_DOCUMENT_VIEWER);
    WebKitMemoryPressureSettings *pressure = webkit_memory_pressure_settings_new();
    webkit_memory_pressure_settings_set_memory_limit(pressure, 256);
    /* Strict first: WebKit refuses a conservative threshold that is not below it. */
    webkit_memory_pressure_settings_set_strict_threshold(pressure, 0.75);
    webkit_memory_pressure_settings_set_conservative_threshold(pressure, 0.5);
    webkit_memory_pressure_settings_set_kill_threshold(pressure, 0.0);
    webkit_network_session_set_memory_pressure_settings(pressure);
    webkit_memory_pressure_settings_free(pressure);

    /* Ephemeral network session keeps cookies, HTTP cache and web storage in memory only. */
    WebKitNetworkSession *session = webkit_network_session_new_ephemeral();
    WebKitWebView *web_view = WEBKIT_WEB_VIEW(g_object_new(
        WEBKIT_TYPE_WEB_VIEW,
        "network-session", session,
        NULL));
    g_object_unref(session);

    WebKitSettings *settings = webkit_web_view_get_settings(web_view);
    webkit_settings_set_enable_developer_extras(settings, FALSE);
    if (g_strcmp0(g_getenv("GSK_RENDERER"), "cairo") == 0) {
        /* GTK and WebKit choose their rendering backends independently. */
        webkit_settings_set_hardware_acceleration_policy(settings, WEBKIT_HARDWARE_ACCELERATION_POLICY_NEVER);
    }

    g_signal_connect(web_view, "decide-policy", G_CALLBACK(on_decide_policy), state);
    g_signal_connect(web_view, "create", G_CALLBACK(on_create_web_view), state);
    g_signal_connect(web_view, "script-dialog", G_CALLBACK(on_script_dialog), NULL);
    g_signal_connect(web_view, "print", G_CALLBACK(on_print), NULL);
    g_signal_connect(web_view, "run-file-chooser", G_CALLBACK(on_run_file_chooser), NULL);
    g_signal_connect(web_view, "run-color-chooser", G_CALLBACK(on_run_color_chooser), NULL);

    gtk_window_set_child(GTK_WINDOW(window), GTK_WIDGET(web_view));

    g_mutex_lock(&state->mu);
    state->window = GTK_WINDOW(window);
    state->web_view = web_view;
    g_mutex_unlock(&state->mu);

    webkit_web_view_load_uri(web_view, state->url);
    gtk_window_present(GTK_WINDOW(window));
    rolecallWindowPresented(state->handle);
}

static gboolean quit_app_idle(gpointer data) {
    GApplication *app = G_APPLICATION(data);
    g_application_quit(app);
    return G_SOURCE_REMOVE;
}

void rolecall_request_quit(rolecall_app_state *state) {
    if (state == NULL) {
        return;
    }
    g_mutex_lock(&state->mu);
    state->quit_requested = TRUE;
    if (state->running && state->app != NULL) {
        GApplication *app = G_APPLICATION(g_object_ref(state->app));
        g_idle_add_full(G_PRIORITY_DEFAULT_IDLE, quit_app_idle, app, g_object_unref);
    }
    g_mutex_unlock(&state->mu);
}

static gboolean reload_webview_idle(gpointer data) {
    rolecall_app_state *state = (rolecall_app_state *)data;
    g_mutex_lock(&state->mu);
    WebKitWebView *web_view = (state->running && state->web_view != NULL)
        ? WEBKIT_WEB_VIEW(g_object_ref(state->web_view))
        : NULL;
    g_mutex_unlock(&state->mu);
    if (web_view != NULL) {
        webkit_web_view_reload(web_view);
        g_object_unref(web_view);
    }
    return G_SOURCE_REMOVE;
}

int rolecall_reload(rolecall_app_state *state) {
    if (state == NULL) {
        return 0;
    }
    g_mutex_lock(&state->mu);
    gboolean ok = state->running && state->web_view != NULL;
    if (ok) {
        rolecall_state_ref(state);
        g_idle_add_full(G_PRIORITY_DEFAULT_IDLE, reload_webview_idle, state, rolecall_state_unref_cb);
    }
    g_mutex_unlock(&state->mu);
    return ok ? 1 : 0;
}

typedef struct {
    rolecall_app_state *state;
    char *uri;
} rolecall_open_req;

static void open_req_free(gpointer data) {
    rolecall_open_req *req = (rolecall_open_req *)data;
    g_free(req->uri);
    rolecall_state_unref(req->state);
    g_free(req);
}

static gboolean open_external_idle(gpointer data) {
    rolecall_open_req *req = (rolecall_open_req *)data;
    g_mutex_lock(&req->state->mu);
    gboolean running = req->state->running;
    g_mutex_unlock(&req->state->mu);
    if (running) {
        open_external_uri(req->state, req->uri);
    }
    return G_SOURCE_REMOVE;
}

int rolecall_open_external(rolecall_app_state *state, const char *uri) {
    if (state == NULL || uri == NULL || uri[0] == '\0') {
        return 0;
    }
    g_mutex_lock(&state->mu);
    gboolean ok = state->running;
    if (ok) {
        rolecall_open_req *req = g_new0(rolecall_open_req, 1);
        rolecall_state_ref(state);
        req->state = state;
        req->uri = g_strdup(uri);
        g_idle_add_full(G_PRIORITY_DEFAULT_IDLE, open_external_idle, req, open_req_free);
    }
    g_mutex_unlock(&state->mu);
    return ok ? 1 : 0;
}

typedef struct {
    rolecall_app_state *state;
    char *title;
    char *initial;
    uint64_t req_id;
} rolecall_pick_req;

typedef struct {
    rolecall_app_state *state;
    uint64_t req_id;
} rolecall_pick_cb;

static void pick_req_free(gpointer data) {
    rolecall_pick_req *req = (rolecall_pick_req *)data;
    g_free(req->title);
    g_free(req->initial);
    rolecall_state_unref(req->state);
    g_free(req);
}

#if GTK_CHECK_VERSION(4, 10, 0)
static void on_pick_folder_done(GObject *source, GAsyncResult *res, gpointer user_data) {
    rolecall_pick_cb *cb = (rolecall_pick_cb *)user_data;
    cb->state->folder_dialogs--;
    GError *err = NULL;
    GFile *file = gtk_file_dialog_select_folder_finish(GTK_FILE_DIALOG(source), res, &err);

    g_mutex_lock(&cb->state->mu);
    gboolean running = cb->state->running;
    uintptr_t handle = cb->state->handle;
    g_mutex_unlock(&cb->state->mu);

    if (running) {
        if (file != NULL) {
            char *path = g_file_get_path(file);
            if (path != NULL) {
                rolecallPickFolderDone(handle, cb->req_id, path, 1, NULL);
                g_free(path);
            } else {
                rolecallPickFolderDone(handle, cb->req_id, NULL, 0, "selected folder is not a local path");
            }
        } else if (err != NULL) {
            if (g_error_matches(err, GTK_DIALOG_ERROR, GTK_DIALOG_ERROR_DISMISSED) ||
                g_error_matches(err, GTK_DIALOG_ERROR, GTK_DIALOG_ERROR_CANCELLED) ||
                g_error_matches(err, G_IO_ERROR, G_IO_ERROR_CANCELLED)) {
                rolecallPickFolderDone(handle, cb->req_id, NULL, 0, NULL);
            } else {
                rolecallPickFolderDone(handle, cb->req_id, NULL, 0, err->message);
            }
        } else {
            rolecallPickFolderDone(handle, cb->req_id, NULL, 0, NULL);
        }
    }

    if (file != NULL) {
        g_object_unref(file);
    }
    if (err != NULL) {
        g_error_free(err);
    }
    rolecall_state_unref(cb->state);
    g_free(cb);
}
#endif

static gboolean pick_folder_idle(gpointer data) {
    rolecall_pick_req *req = (rolecall_pick_req *)data;
    g_mutex_lock(&req->state->mu);
    gboolean running = req->state->running;
    uintptr_t handle = req->state->handle;
    GtkWindow *win = (running && req->state->window != NULL)
        ? GTK_WINDOW(g_object_ref(req->state->window))
        : NULL;
    g_mutex_unlock(&req->state->mu);

    if (!running) {
        if (win != NULL) {
            g_object_unref(win);
        }
        return G_SOURCE_REMOVE;
    }
    if (win == NULL) {
        rolecallPickFolderDone(handle, req->req_id, NULL, 0, "desktop window is not running");
        return G_SOURCE_REMOVE;
    }

    if (rolecallQuestionOpen()) {
        rolecallPickFolderDone(handle, req->req_id, NULL, 0, "answer the Editor question first");
        g_object_unref(win);
        return G_SOURCE_REMOVE;
    }

#if GTK_CHECK_VERSION(4, 10, 0)
    GtkFileDialog *dialog = gtk_file_dialog_new();
    gtk_file_dialog_set_modal(dialog, TRUE);
    if (req->title != NULL && req->title[0] != '\0') {
        gtk_file_dialog_set_title(dialog, req->title);
    }
    if (req->initial != NULL && req->initial[0] != '\0') {
        GFile *folder = g_file_new_for_path(req->initial);
        if (folder != NULL) {
            gtk_file_dialog_set_initial_folder(dialog, folder);
            g_object_unref(folder);
        }
    }

    rolecall_pick_cb *cb = g_new0(rolecall_pick_cb, 1);
    rolecall_state_ref(req->state);
    cb->state = req->state;
    cb->req_id = req->req_id;

    /* No GCancellable: GTK's portal chooser crashes if it is closed before it has
     * finished opening, and nothing says when it has. */
    req->state->folder_dialogs++;
    gtk_file_dialog_select_folder(dialog, win, NULL, on_pick_folder_done, cb);
    g_object_unref(dialog);
#else
    rolecallPickFolderDone(handle, req->req_id, NULL, 0, "folder picker requires GTK 4.10 or newer");
#endif
    g_object_unref(win);
    return G_SOURCE_REMOVE;
}

int rolecall_pick_folder(rolecall_app_state *state, const char *title, const char *initial, uint64_t req_id) {
    if (state == NULL) {
        return 0;
    }
    g_mutex_lock(&state->mu);
    if (!state->running) {
        g_mutex_unlock(&state->mu);
        return 0;
    }
    rolecall_pick_req *req = g_new0(rolecall_pick_req, 1);
    rolecall_state_ref(state);
    req->state = state;
    req->title = g_strdup(title != NULL ? title : "");
    req->initial = g_strdup(initial != NULL ? initial : "");
    req->req_id = req_id;
    g_idle_add_full(G_PRIORITY_DEFAULT_IDLE, pick_folder_idle, req, pick_req_free);
    g_mutex_unlock(&state->mu);
    return 1;
}

typedef struct {
    rolecall_app_state *state;
    char *message;
    char *detail;
    char *accept;
    uint64_t req_id;
    GCancellable *cancellable;
} rolecall_confirm_req;

static void confirm_req_free(gpointer data) {
    rolecall_confirm_req *req = (rolecall_confirm_req *)data;
    g_free(req->message);
    g_free(req->detail);
    g_free(req->accept);
    g_object_unref(req->cancellable);
    rolecall_state_unref(req->state);
    g_free(req);
}

#if GTK_CHECK_VERSION(4, 10, 0)
/* The buttons, in order. Closing the message or pressing Escape answers Cancel. */
enum { ROLECALL_CONFIRM_CANCEL = 0, ROLECALL_CONFIRM_ACCEPT = 1 };

static void on_confirm_done(GObject *source, GAsyncResult *res, gpointer user_data) {
    rolecall_pick_cb *cb = (rolecall_pick_cb *)user_data;
    GError *err = NULL;
    int button = gtk_alert_dialog_choose_finish(GTK_ALERT_DIALOG(source), res, &err);

    g_mutex_lock(&cb->state->mu);
    gboolean running = cb->state->running;
    uintptr_t handle = cb->state->handle;
    g_mutex_unlock(&cb->state->mu);

    if (running) {
        if (err != NULL &&
            !g_error_matches(err, GTK_DIALOG_ERROR, GTK_DIALOG_ERROR_DISMISSED) &&
            !g_error_matches(err, GTK_DIALOG_ERROR, GTK_DIALOG_ERROR_CANCELLED)) {
            rolecallConfirmDone(handle, cb->req_id, 0, err->message);
        } else {
            rolecallConfirmDone(handle, cb->req_id, err == NULL && button == ROLECALL_CONFIRM_ACCEPT, NULL);
        }
    }
    if (err != NULL) {
        g_error_free(err);
    }
    rolecall_state_unref(cb->state);
    g_free(cb);
}
#endif

static gboolean confirm_idle(gpointer data) {
    rolecall_confirm_req *req = (rolecall_confirm_req *)data;
    g_mutex_lock(&req->state->mu);
    gboolean running = req->state->running;
    uintptr_t handle = req->state->handle;
    GtkWindow *win = (running && req->state->window != NULL)
        ? GTK_WINDOW(g_object_ref(req->state->window))
        : NULL;
    g_mutex_unlock(&req->state->mu);

    if (!running) {
        return G_SOURCE_REMOVE;
    }
    if (win == NULL) {
        rolecallConfirmDone(handle, req->req_id, 0, "desktop window is not running");
        return G_SOURCE_REMOVE;
    }

    /* One abandoned by its request stays open, and may yet come to the front. */
    if (req->state->folder_dialogs > 0) {
        rolecallConfirmDone(handle, req->req_id, 0, "close the open folder window first");
        g_object_unref(win);
        return G_SOURCE_REMOVE;
    }

#if GTK_CHECK_VERSION(4, 10, 0)
    const char *buttons[] = {"Cancel", req->accept, NULL};
    GtkAlertDialog *dialog = gtk_alert_dialog_new("%s", req->message);
    gtk_alert_dialog_set_detail(dialog, req->detail);
    gtk_alert_dialog_set_buttons(dialog, buttons);
    gtk_alert_dialog_set_cancel_button(dialog, ROLECALL_CONFIRM_CANCEL);
    gtk_alert_dialog_set_default_button(dialog, ROLECALL_CONFIRM_CANCEL);
    gtk_alert_dialog_set_modal(dialog, TRUE);

    rolecall_pick_cb *cb = g_new0(rolecall_pick_cb, 1);
    rolecall_state_ref(req->state);
    cb->state = req->state;
    cb->req_id = req->req_id;

    gtk_alert_dialog_choose(dialog, win, req->cancellable, on_confirm_done, cb);
    g_object_unref(dialog);
#else
    rolecallConfirmDone(handle, req->req_id, 0, "native messages require GTK 4.10 or newer");
#endif
    g_object_unref(win);
    return G_SOURCE_REMOVE;
}

void *rolecall_confirm(rolecall_app_state *state, const char *message, const char *detail, const char *accept, uint64_t req_id) {
    if (state == NULL) {
        return NULL;
    }
    g_mutex_lock(&state->mu);
    if (!state->running) {
        g_mutex_unlock(&state->mu);
        return NULL;
    }
    GCancellable *cancellable = g_cancellable_new();
    rolecall_confirm_req *req = g_new0(rolecall_confirm_req, 1);
    rolecall_state_ref(state);
    req->state = state;
    req->message = g_strdup(message);
    req->detail = g_strdup(detail);
    req->accept = g_strdup(accept);
    req->req_id = req_id;
    req->cancellable = G_CANCELLABLE(g_object_ref(cancellable));
    g_idle_add_full(G_PRIORITY_DEFAULT_IDLE, confirm_idle, req, confirm_req_free);
    g_mutex_unlock(&state->mu);
    return cancellable;
}

static gboolean cancel_pick_idle(gpointer data) {
    g_cancellable_cancel(G_CANCELLABLE(data));
    return G_SOURCE_REMOVE;
}

/* GTK closes a dialog from the "cancelled" signal, which runs on the thread that cancels,
 * so the cancel goes to the main loop. Queued after the idle that opens the message, at the
 * same priority, it also reaches a message that is not open yet. Only for dialogs that are
 * open once that idle has run, as a message is. */
void rolecall_cancel_pick(void *cancellable) {
    if (cancellable != NULL) {
        g_idle_add_full(G_PRIORITY_DEFAULT_IDLE, cancel_pick_idle,
                        g_object_ref(G_CANCELLABLE(cancellable)), g_object_unref);
    }
}

void rolecall_cancellable_unref(void *cancellable) {
    if (cancellable != NULL) {
        g_object_unref(G_CANCELLABLE(cancellable));
    }
}

int rolecall_run(rolecall_app_state *state) {
    g_set_application_name(state->title);

    GtkApplication *app = gtk_application_new(state->app_id, G_APPLICATION_NON_UNIQUE);
    g_signal_connect(app, "activate", G_CALLBACK(on_activate), state);

    g_mutex_lock(&state->mu);
    state->app = app;
    state->running = TRUE;
    g_mutex_unlock(&state->mu);

    int status = g_application_run(G_APPLICATION(app), 0, NULL);

    stop_portal_watch(state);

    g_mutex_lock(&state->mu);
    state->running = FALSE;
    state->app = NULL;
    state->window = NULL;
    state->web_view = NULL;
    g_mutex_unlock(&state->mu);

    g_object_unref(app);
    return status;
}
