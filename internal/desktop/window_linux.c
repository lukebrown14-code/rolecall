//go:build linux && !nogui

#include "window_linux.h"
#include "_cgo_export.h"

#include <gtk/gtk.h>
#include <webkit/webkit.h>

struct rolecall_app_state {
    char *app_id;
    char *title;
    char *url;
    int width;
    int height;
    int min_width;
    int min_height;
    uintptr_t handle;

    GtkWindow *window;

    GMutex mu;
    GtkApplication *app;
    gboolean running;
    gboolean quit_requested;
};

int rolecall_has_display(void) {
    return gtk_init_check() ? 1 : 0;
}

rolecall_app_state *rolecall_state_new(const rolecall_window_config *cfg) {
    rolecall_app_state *state = g_new0(rolecall_app_state, 1);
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
    if (state == NULL) {
        return;
    }
    g_mutex_clear(&state->mu);
    g_free(state->app_id);
    g_free(state->title);
    g_free(state->url);
    g_free(state);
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
    GtkUriLauncher *launcher = gtk_uri_launcher_new(uri);
    gtk_uri_launcher_launch(launcher, state->window, NULL, on_uri_launched, g_strdup(uri));
    g_object_unref(launcher);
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
    state->window = NULL;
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
    state->window = GTK_WINDOW(window);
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
    g_mutex_unlock(&state->mu);

    g_object_unref(app);
    return status;
}
