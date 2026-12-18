#ifndef ROLECALL_DESKTOP_WINDOW_LINUX_H
#define ROLECALL_DESKTOP_WINDOW_LINUX_H

#include <stdint.h>

enum {
    ROLECALL_NAV_BLOCK = 0,
    ROLECALL_NAV_ALLOW = 1,
    ROLECALL_NAV_OPEN_EXTERNAL = 2
};

typedef struct rolecall_app_state rolecall_app_state;

typedef struct {
    const char *app_id;
    const char *title;
    const char *url;
    int width;
    int height;
    int min_width;
    int min_height;
    uintptr_t handle;
} rolecall_window_config;

int rolecall_has_display(void);
rolecall_app_state *rolecall_state_new(const rolecall_window_config *cfg);
int rolecall_run(rolecall_app_state *state);
void rolecall_request_quit(rolecall_app_state *state);
void rolecall_state_free(rolecall_app_state *state);

#endif
