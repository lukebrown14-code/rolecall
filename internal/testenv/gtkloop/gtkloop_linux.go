//go:build linux && !nogui

package gtkloop

/*
#cgo pkg-config: gio-2.0
#include <gio/gio.h>

typedef struct {
    GCancellable *cancellable;
    GThread *loop;
    gboolean heard;
    gboolean on_loop;
} gtkloop_dialog;

static void gtkloop_cancelled(GCancellable *cancellable, gpointer data) {
    gtkloop_dialog *d = data;
    d->heard = TRUE;
    d->on_loop = g_thread_self() == d->loop;
}

// Like GTK's dialogs, this connects rather than using g_cancellable_connect, so a
// cancel that came first is never heard.
static gboolean gtkloop_open(gpointer data) {
    gtkloop_dialog *d = data;
    g_signal_connect(d->cancellable, "cancelled", G_CALLBACK(gtkloop_cancelled), d);
    return G_SOURCE_REMOVE;
}

static void gtkloop_run(gtkloop_dialog *d) {
    d->loop = g_thread_self();
    while (g_main_context_iteration(NULL, FALSE)) {
    }
}

static gtkloop_dialog *gtkloop_new(void) {
    gtkloop_dialog *d = g_new0(gtkloop_dialog, 1);
    d->cancellable = g_cancellable_new();
    g_idle_add(gtkloop_open, d);
    return d;
}

static void gtkloop_free(gtkloop_dialog *d) {
    g_object_unref(d->cancellable);
    g_free(d);
}
*/
import "C"

import "unsafe"

// Dialog is one dialog queued to open on the main loop, as Rolecall's are. The caller
// locks its goroutine to a thread, which becomes the main loop's thread.
type Dialog struct{ d *C.gtkloop_dialog }

// New queues a dialog to open the next time the loop runs.
func New() Dialog { return Dialog{C.gtkloop_new()} }

// Cancellable is the dialog's GCancellable.
func (d Dialog) Cancellable() unsafe.Pointer { return unsafe.Pointer(d.d.cancellable) }

// Run runs the main loop on this thread until it has no more work.
func (d Dialog) Run() { C.gtkloop_run(d.d) }

// Cancelled reports whether the dialog heard a cancel, and on the main loop's thread.
func (d Dialog) Cancelled() (heard, onLoop bool) { return d.d.heard != 0, d.d.on_loop != 0 }

// Close frees the dialog.
func (d Dialog) Close() { C.gtkloop_free(d.d) }
