// Package gtkloop stands in for a native dialog on GTK's main loop, so a test can see
// which thread a cancel reaches it on. It needs GLib but no display. Only tests import it.
package gtkloop
