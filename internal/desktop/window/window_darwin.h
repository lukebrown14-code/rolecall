#ifndef ROLECALL_DESKTOP_WINDOW_DARWIN_H
#define ROLECALL_DESKTOP_WINDOW_DARWIN_H

#include <stdint.h>

enum {
    ROLECALL_NAV_BLOCK = 0,
    ROLECALL_NAV_ALLOW = 1,
    ROLECALL_NAV_OPEN_EXTERNAL = 2
};

enum {
    ROLECALL_APPEARANCE_SYSTEM = 0,
    ROLECALL_APPEARANCE_LIGHT = 1,
    ROLECALL_APPEARANCE_DARK = 2
};

/* Opaque to Go: a retained RolecallShell Objective-C object. */
typedef struct rolecall_app_state rolecall_app_state;

typedef struct {
    const char *title;
    const char *url;
    int width;
    int height;
    int min_width;
    int min_height;
    int appearance;
    uintptr_t handle;
} rolecall_window_config;

int rolecall_is_main_thread(void);
int rolecall_has_display(void);
rolecall_app_state *rolecall_state_new(const rolecall_window_config *cfg);
int rolecall_run(rolecall_app_state *state);
void rolecall_request_quit(rolecall_app_state *state);
void rolecall_state_free(rolecall_app_state *state);
int rolecall_reload(rolecall_app_state *state);
int rolecall_open_external(rolecall_app_state *state, const char *uri);
int rolecall_set_appearance(rolecall_app_state *state, int appearance);
int rolecall_pick_folder(rolecall_app_state *state, const char *title, const char *initial, uint64_t req_id);
int rolecall_confirm(rolecall_app_state *state, const char *message, const char *detail, const char *accept, uint64_t req_id);
void rolecall_cancel_pick(rolecall_app_state *state, uint64_t req_id);

#endif
