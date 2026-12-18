//go:build linux && !nogui

#include "window_linux.h"
#include "_cgo_export.h"

#include <gtk/gtk.h>
#include <webkit/webkit.h>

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
    gboolean running;
    gboolean quit_requested;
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
    state->handle = cfg->handle;
    g_mutex_init(&state->mu);
    return state;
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

    GtkWidget *window = gtk_application_window_new(app);
    gtk_window_set_title(GTK_WINDOW(window), state->title);
    gtk_window_set_default_size(GTK_WINDOW(window), state->width, state->height);
    gtk_widget_set_size_request(window, state->min_width, state->min_height);
    g_signal_connect(window, "destroy", G_CALLBACK(on_window_destroy), state);

    /* Ephemeral network session keeps cookies, HTTP cache and web storage in memory only. */
    WebKitNetworkSession *session = webkit_network_session_new_ephemeral();
    WebKitWebView *web_view = WEBKIT_WEB_VIEW(g_object_new(
        WEBKIT_TYPE_WEB_VIEW,
        "network-session", session,
        NULL));
    g_object_unref(session);

    WebKitSettings *settings = webkit_web_view_get_settings(web_view);
    webkit_settings_set_enable_developer_extras(settings, FALSE);

    g_signal_connect(web_view, "decide-policy", G_CALLBACK(on_decide_policy), state);
    g_signal_connect(web_view, "create", G_CALLBACK(on_create_web_view), state);

    gtk_window_set_child(GTK_WINDOW(window), GTK_WIDGET(web_view));

    g_mutex_lock(&state->mu);
    state->window = GTK_WINDOW(window);
    state->web_view = web_view;
    g_mutex_unlock(&state->mu);

    webkit_web_view_load_uri(web_view, state->url);
    gtk_window_present(GTK_WINDOW(window));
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
    GCancellable *cancellable;
} rolecall_pick_req;

typedef struct {
    rolecall_app_state *state;
    uint64_t req_id;
} rolecall_pick_cb;

static void pick_req_free(gpointer data) {
    rolecall_pick_req *req = (rolecall_pick_req *)data;
    g_free(req->title);
    g_free(req->initial);
    if (req->cancellable != NULL) {
        g_object_unref(req->cancellable);
    }
    rolecall_state_unref(req->state);
    g_free(req);
}

#if GTK_CHECK_VERSION(4, 10, 0)
static void on_pick_folder_done(GObject *source, GAsyncResult *res, gpointer user_data) {
    rolecall_pick_cb *cb = (rolecall_pick_cb *)user_data;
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

    gtk_file_dialog_select_folder(dialog, win, req->cancellable, on_pick_folder_done, cb);
    g_object_unref(dialog);
#else
    rolecallPickFolderDone(handle, req->req_id, NULL, 0, "folder picker requires GTK 4.10 or newer");
#endif
    g_object_unref(win);
    return G_SOURCE_REMOVE;
}

void *rolecall_pick_folder(rolecall_app_state *state, const char *title, const char *initial, uint64_t req_id) {
    if (state == NULL) {
        return NULL;
    }
    g_mutex_lock(&state->mu);
    if (!state->running) {
        g_mutex_unlock(&state->mu);
        return NULL;
    }
    GCancellable *cancellable = g_cancellable_new();
    rolecall_pick_req *req = g_new0(rolecall_pick_req, 1);
    rolecall_state_ref(state);
    req->state = state;
    req->title = g_strdup(title != NULL ? title : "");
    req->initial = g_strdup(initial != NULL ? initial : "");
    req->req_id = req_id;
    req->cancellable = G_CANCELLABLE(g_object_ref(cancellable));
    g_idle_add_full(G_PRIORITY_DEFAULT_IDLE, pick_folder_idle, req, pick_req_free);
    g_mutex_unlock(&state->mu);
    return cancellable;
}

void rolecall_cancel_pick(void *cancellable) {
    if (cancellable != NULL) {
        g_cancellable_cancel(G_CANCELLABLE(cancellable));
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

    g_mutex_lock(&state->mu);
    state->running = FALSE;
    state->app = NULL;
    state->window = NULL;
    state->web_view = NULL;
    g_mutex_unlock(&state->mu);

    g_object_unref(app);
    return status;
}
