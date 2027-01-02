//go:build darwin && !nogui

// The macOS native window: AppKit + WKWebView over the loopback server (ADR-0014). It
// mirrors window_linux.c. Every AppKit call runs on the main thread: rolecall_run is
// entered from the locked main goroutine, and calls from other goroutines hop onto the
// main dispatch queue, which [NSApp run] drains.

#import <Cocoa/Cocoa.h>
#import <CoreGraphics/CoreGraphics.h>
#import <WebKit/WebKit.h>
#include <pthread.h>

#include "window_darwin.h"
#include "_cgo_export.h"

#if !__has_feature(objc_arc)
#error "window_darwin.m must be compiled with -fobjc-arc"
#endif

/* [NSApp stop:] only takes effect after the next event, so post one to wake the loop. */
static void rolecall_stop_app(void) {
    [NSApp stop:nil];
    NSEvent *wake = [NSEvent otherEventWithType:NSEventTypeApplicationDefined
                                       location:NSZeroPoint
                                  modifierFlags:0
                                      timestamp:0
                                   windowNumber:0
                                        context:nil
                                        subtype:0
                                          data1:0
                                          data2:0];
    [NSApp postEvent:wake atStart:YES];
}

static NSMenuItem *rolecall_add_item(NSMenu *menu, NSString *title, SEL action, NSString *key,
                                     NSEventModifierFlags modifiers) {
    NSMenuItem *item = [menu addItemWithTitle:title action:action keyEquivalent:key];
    item.keyEquivalentModifierMask = modifiers;
    return item;
}

@interface RolecallShell : NSObject <NSApplicationDelegate, NSWindowDelegate, WKNavigationDelegate, WKUIDelegate>
- (instancetype)initWithConfig:(const rolecall_window_config *)cfg;
@end

@implementation RolecallShell {
    /* Set once in init. */
    NSString *_title;
    NSSize _size;
    NSSize _minSize;
    uintptr_t _handle;

    /* Guarded by @synchronized(self): read from any thread. */
    BOOL _running;
    BOOL _quitRequested;

    /* Main thread only. */
    NSString *_url;
    int _appearance;
    NSWindow *_window;
    WKWebView *_webView;
    NSMutableDictionary<NSNumber *, NSOpenPanel *> *_picks;
    NSMutableDictionary<NSNumber *, NSAlert *> *_alerts;
}

- (instancetype)initWithConfig:(const rolecall_window_config *)cfg {
    self = [super init];
    if (self != nil) {
        _title = [NSString stringWithUTF8String:cfg->title];
        _url = [NSString stringWithUTF8String:cfg->url];
        _size = NSMakeSize(cfg->width, cfg->height);
        _minSize = NSMakeSize(cfg->min_width, cfg->min_height);
        _appearance = cfg->appearance;
        _handle = cfg->handle;
        _picks = [NSMutableDictionary dictionary];
        _alerts = [NSMutableDictionary dictionary];
    }
    return self;
}

- (BOOL)isRunning {
    @synchronized (self) {
        return _running;
    }
}

- (BOOL)markRunning {
    @synchronized (self) {
        if (_quitRequested) {
            return NO;
        }
        _running = YES;
        return YES;
    }
}

- (void)markStopped {
    @synchronized (self) {
        _running = NO;
    }
}

- (BOOL)requestQuit {
    @synchronized (self) {
        _quitRequested = YES;
        return _running;
    }
}

/* Main menu: App, Edit and Window, so the standard Cmd shortcuts reach the WebView. */
- (NSMenu *)buildMainMenu {
    NSEventModifierFlags cmd = NSEventModifierFlagCommand;
    NSMenu *bar = [[NSMenu alloc] init];

    NSMenu *appMenu = [[NSMenu alloc] initWithTitle:_title];
    rolecall_add_item(appMenu, [@"About " stringByAppendingString:_title],
                      @selector(orderFrontStandardAboutPanel:), @"", 0);
    [appMenu addItem:[NSMenuItem separatorItem]];
    rolecall_add_item(appMenu, [@"Hide " stringByAppendingString:_title], @selector(hide:), @"h", cmd);
    rolecall_add_item(appMenu, @"Hide Others", @selector(hideOtherApplications:), @"h",
                      cmd | NSEventModifierFlagOption);
    rolecall_add_item(appMenu, @"Show All", @selector(unhideAllApplications:), @"", 0);
    [appMenu addItem:[NSMenuItem separatorItem]];
    rolecall_add_item(appMenu, [@"Quit " stringByAppendingString:_title], @selector(terminate:), @"q", cmd);
    [bar addItemWithTitle:@"" action:NULL keyEquivalent:@""].submenu = appMenu;

    NSMenu *editMenu = [[NSMenu alloc] initWithTitle:@"Edit"];
    rolecall_add_item(editMenu, @"Undo", @selector(undo:), @"z", cmd);
    rolecall_add_item(editMenu, @"Redo", @selector(redo:), @"z", cmd | NSEventModifierFlagShift);
    [editMenu addItem:[NSMenuItem separatorItem]];
    rolecall_add_item(editMenu, @"Cut", @selector(cut:), @"x", cmd);
    rolecall_add_item(editMenu, @"Copy", @selector(copy:), @"c", cmd);
    rolecall_add_item(editMenu, @"Paste", @selector(paste:), @"v", cmd);
    rolecall_add_item(editMenu, @"Select All", @selector(selectAll:), @"a", cmd);
    [bar addItemWithTitle:@"Edit" action:NULL keyEquivalent:@""].submenu = editMenu;

    NSMenu *windowMenu = [[NSMenu alloc] initWithTitle:@"Window"];
    rolecall_add_item(windowMenu, @"Minimize", @selector(performMiniaturize:), @"m", cmd);
    rolecall_add_item(windowMenu, @"Zoom", @selector(performZoom:), @"", 0);
    rolecall_add_item(windowMenu, @"Close", @selector(performClose:), @"w", cmd);
    [windowMenu addItem:[NSMenuItem separatorItem]];
    rolecall_add_item(windowMenu, @"Bring All to Front", @selector(arrangeInFront:), @"", 0);
    [bar addItemWithTitle:@"Window" action:NULL keyEquivalent:@""].submenu = windowMenu;
    NSApp.windowsMenu = windowMenu;

    return bar;
}

/* NSApp's appearance also covers sheets and open panels, so they match the page. nil
   follows the system setting as it changes. */
- (void)applyAppearance {
    switch (_appearance) {
    case ROLECALL_APPEARANCE_LIGHT:
        NSApp.appearance = [NSAppearance appearanceNamed:NSAppearanceNameAqua];
        break;
    case ROLECALL_APPEARANCE_DARK:
        NSApp.appearance = [NSAppearance appearanceNamed:NSAppearanceNameDarkAqua];
        break;
    default:
        NSApp.appearance = nil;
        break;
    }
}

- (void)openWindow {
    NSRect frame = NSMakeRect(0, 0, _size.width, _size.height);
    NSWindowStyleMask style = NSWindowStyleMaskTitled | NSWindowStyleMaskClosable |
                              NSWindowStyleMaskMiniaturizable | NSWindowStyleMaskResizable;
    NSWindow *window = [[NSWindow alloc] initWithContentRect:frame
                                                   styleMask:style
                                                     backing:NSBackingStoreBuffered
                                                       defer:NO];
    window.releasedWhenClosed = NO;
    window.title = _title;
    window.contentMinSize = _minSize;
    window.tabbingMode = NSWindowTabbingModeDisallowed;
    window.delegate = self;
    [window center];

    /* Non-persistent data store keeps cookies, HTTP cache and web storage in memory only. */
    WKWebViewConfiguration *config = [[WKWebViewConfiguration alloc] init];
    config.websiteDataStore = [WKWebsiteDataStore nonPersistentDataStore];
    WKWebView *webView = [[WKWebView alloc] initWithFrame:frame configuration:config];
    webView.navigationDelegate = self;
    webView.UIDelegate = self;
    webView.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
    window.contentView = webView;

    _window = window;
    _webView = webView;
    [self applyAppearance];

    /* The sign-in link works once; drop our copy as soon as it is loaded. */
    NSURL *url = [NSURL URLWithString:_url];
    _url = nil;
    if (url != nil) {
        [webView loadRequest:[NSURLRequest requestWithURL:url]];
    }
    [window makeKeyAndOrderFront:nil];
    if (@available(macOS 14.0, *)) {
        [NSApp activate];
    } else {
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
        [NSApp activateIgnoringOtherApps:YES];
#pragma clang diagnostic pop
    }
}

- (int)run {
    [NSApplication sharedApplication];
    if (![self markRunning]) {
        return 0;
    }
    [NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
    NSApp.delegate = self;
    NSApp.mainMenu = [self buildMainMenu];

    [NSApp run];

    /* Go fails any pending folder pick once Run returns, so open panels are just dropped. */
    [self markStopped];
    [_picks removeAllObjects];
    [_alerts removeAllObjects];
    _webView.navigationDelegate = nil;
    _webView.UIDelegate = nil;
    [_webView stopLoading];
    _window.delegate = nil;
    [_window orderOut:nil];
    _webView = nil;
    _window = nil;
    NSApp.delegate = nil;
    return 0;
}

#pragma mark NSApplicationDelegate

- (void)applicationDidFinishLaunching:(NSNotification *)notification {
    (void)notification;
    [self openWindow];
}

/* Cmd+Q and the Quit menu item: stop the loop so Go can shut the server down, instead of
   letting AppKit exit the process. */
- (NSApplicationTerminateReply)applicationShouldTerminate:(NSApplication *)sender {
    (void)sender;
    rolecall_stop_app();
    return NSTerminateCancel;
}

#pragma mark NSWindowDelegate

/* Closing the one window (Cmd+W or the close button) ends the app. */
- (void)windowWillClose:(NSNotification *)notification {
    (void)notification;
    rolecall_stop_app();
}

#pragma mark Navigation policy

- (int)classify:(NSURL *)url {
    NSString *uri = url.absoluteString;
    if (uri == nil || ![self isRunning]) {
        return ROLECALL_NAV_BLOCK;
    }
    return rolecallClassifyNavigation(_handle, (char *)uri.UTF8String);
}

- (void)openExternal:(NSString *)uri {
    if (uri.length == 0 || ![self isRunning]) {
        return;
    }
    char *raw = (char *)uri.UTF8String;
    if (rolecallOpenExternal(_handle, raw) != 0) {
        return;
    }
    NSURL *url = [NSURL URLWithString:uri];
    if (url == nil || ![[NSWorkspace sharedWorkspace] openURL:url]) {
        rolecallOpenExternalFallback(raw);
    }
}

- (void)webView:(WKWebView *)webView
    decidePolicyForNavigationAction:(WKNavigationAction *)action
                    decisionHandler:(void (^)(WKNavigationActionPolicy))decisionHandler {
    (void)webView;
    NSURL *url = action.request.URL;
    int verdict = [self classify:url];
    /* A nil target frame is a new-window request (target=_blank or window.open). */
    if (verdict == ROLECALL_NAV_ALLOW && action.targetFrame != nil) {
        decisionHandler(WKNavigationActionPolicyAllow);
        return;
    }
    decisionHandler(WKNavigationActionPolicyCancel);
    if (verdict == ROLECALL_NAV_OPEN_EXTERNAL) {
        [self openExternal:url.absoluteString];
    }
}

- (void)webView:(WKWebView *)webView
    decidePolicyForNavigationResponse:(WKNavigationResponse *)response
                      decisionHandler:(void (^)(WKNavigationResponsePolicy))decisionHandler {
    (void)webView;
    if ([self classify:response.response.URL] != ROLECALL_NAV_ALLOW) {
        decisionHandler(WKNavigationResponsePolicyCancel);
        return;
    }
    decisionHandler(WKNavigationResponsePolicyAllow);
}

#pragma mark WKUIDelegate

/* Never open a second WebView: an external https:// link goes to the system browser. */
- (WKWebView *)webView:(WKWebView *)webView
    createWebViewWithConfiguration:(WKWebViewConfiguration *)configuration
               forNavigationAction:(WKNavigationAction *)action
                    windowFeatures:(WKWindowFeatures *)windowFeatures {
    (void)webView;
    (void)configuration;
    (void)windowFeatures;
    NSURL *url = action.request.URL;
    if ([self classify:url] == ROLECALL_NAV_OPEN_EXTERNAL) {
        [self openExternal:url.absoluteString];
    }
    return nil;
}

/* <input type="file"> opens the native open panel as a sheet on the window. */
- (void)webView:(WKWebView *)webView
    runOpenPanelWithParameters:(WKOpenPanelParameters *)parameters
              initiatedByFrame:(WKFrameInfo *)frame
             completionHandler:(void (^)(NSArray<NSURL *> *URLs))completionHandler {
    (void)webView;
    (void)frame;
    if (_window == nil) {
        completionHandler(nil);
        return;
    }
    NSOpenPanel *panel = [NSOpenPanel openPanel];
    panel.canChooseFiles = YES;
    panel.canChooseDirectories = parameters.allowsDirectories;
    panel.allowsMultipleSelection = parameters.allowsMultipleSelection;
    [panel beginSheetModalForWindow:_window
                  completionHandler:^(NSModalResponse result) {
                      completionHandler(result == NSModalResponseOK ? panel.URLs : nil);
                  }];
}

#pragma mark Host actions (main thread)

- (void)reloadWebView {
    if ([self isRunning] && _webView != nil) {
        [_webView reload];
    }
}

- (void)setAppearanceMode:(int)appearance {
    _appearance = appearance;
    if ([self isRunning]) {
        [self applyAppearance];
    }
}

- (void)pickFolderWithTitle:(NSString *)title initial:(NSString *)initial reqID:(uint64_t)reqID {
    if (![self isRunning]) {
        return;
    }
    if (_window == nil) {
        rolecallPickFolderDone(_handle, reqID, NULL, 0, "desktop window is not running");
        return;
    }
    NSOpenPanel *panel = [NSOpenPanel openPanel];
    panel.canChooseFiles = NO;
    panel.canChooseDirectories = YES;
    panel.canCreateDirectories = YES;
    panel.allowsMultipleSelection = NO;
    if (title.length > 0) {
        panel.title = title;
        panel.message = title;
    }
    if (initial.length > 0) {
        panel.directoryURL = [NSURL fileURLWithPath:initial isDirectory:YES];
    }
    NSNumber *key = @(reqID);
    _picks[key] = panel;
    [panel beginSheetModalForWindow:_window
                  completionHandler:^(NSModalResponse result) {
                      [self->_picks removeObjectForKey:key];
                      if (![self isRunning]) {
                          return;
                      }
                      NSURL *chosen = panel.URL;
                      if (result != NSModalResponseOK || chosen == nil) {
                          rolecallPickFolderDone(self->_handle, reqID, NULL, 0, NULL);
                      } else if (!chosen.isFileURL) {
                          rolecallPickFolderDone(self->_handle, reqID, NULL, 0,
                                                 "selected folder is not a local path");
                      } else {
                          rolecallPickFolderDone(self->_handle, reqID,
                                                 (char *)chosen.fileSystemRepresentation, 1, NULL);
                      }
                  }];
}

- (void)cancelPick:(uint64_t)reqID {
    NSOpenPanel *panel = _picks[@(reqID)];
    if (panel != nil) {
        [panel cancel:nil];
    }
    NSAlert *alert = _alerts[@(reqID)];
    if (alert != nil) {
        [_window endSheet:alert.window returnCode:NSModalResponseCancel];
    }
}

/* Cancel is the default button, so Return never accepts. */
- (void)confirmMessage:(NSString *)message detail:(NSString *)detail accept:(NSString *)accept reqID:(uint64_t)reqID {
    if (![self isRunning]) {
        return;
    }
    if (_window == nil) {
        rolecallConfirmDone(_handle, reqID, 0, "desktop window is not running");
        return;
    }
    /* A second sheet waits its turn, so the question would come into view later than it was
     * asked, and could be accepted as soon as it did. */
    if (_window.attachedSheet != nil) {
        rolecallConfirmDone(_handle, reqID, 0, "close the open window dialog first");
        return;
    }
    NSAlert *alert = [[NSAlert alloc] init];
    alert.alertStyle = NSAlertStyleWarning;
    alert.messageText = message;
    alert.informativeText = detail;
    [alert addButtonWithTitle:@"Cancel"].keyEquivalent = @"\r";
    [alert addButtonWithTitle:accept].keyEquivalent = @"";
    NSNumber *key = @(reqID);
    _alerts[key] = alert;
    [alert beginSheetModalForWindow:_window
                  completionHandler:^(NSModalResponse result) {
                      [self->_alerts removeObjectForKey:key];
                      /* Gone before the answer is reported, so that the next question does
                       * not find this one still attached. */
                      [alert.window orderOut:nil];
                      if ([self isRunning]) {
                          rolecallConfirmDone(self->_handle, reqID,
                                              result == NSAlertSecondButtonReturn ? 1 : 0, NULL);
                      }
                  }];
}

@end

static RolecallShell *shell_of(rolecall_app_state *state) {
    return (__bridge RolecallShell *)(void *)state;
}

static NSString *string_or_empty(const char *s) {
    if (s == NULL) {
        return @"";
    }
    NSString *str = [NSString stringWithUTF8String:s];
    return str != nil ? str : @"";
}

int rolecall_is_main_thread(void) {
    return pthread_main_np() != 0 ? 1 : 0;
}

/* A logged-in window server session; there is none over SSH or in a launchd daemon. */
int rolecall_has_display(void) {
    CFDictionaryRef session = CGSessionCopyCurrentDictionary();
    if (session == NULL) {
        return 0;
    }
    CFRelease(session);
    return 1;
}

rolecall_app_state *rolecall_state_new(const rolecall_window_config *cfg) {
    @autoreleasepool {
        RolecallShell *shell = [[RolecallShell alloc] initWithConfig:cfg];
        return (rolecall_app_state *)CFBridgingRetain(shell);
    }
}

void rolecall_state_free(rolecall_app_state *state) {
    if (state != NULL) {
        @autoreleasepool {
            (void)CFBridgingRelease((CFTypeRef)state);
        }
    }
}

int rolecall_run(rolecall_app_state *state) {
    @autoreleasepool {
        return [shell_of(state) run];
    }
}

void rolecall_request_quit(rolecall_app_state *state) {
    if (state == NULL) {
        return;
    }
    if ([shell_of(state) requestQuit]) {
        dispatch_async(dispatch_get_main_queue(), ^{
            rolecall_stop_app();
        });
    }
}

int rolecall_reload(rolecall_app_state *state) {
    RolecallShell *shell = shell_of(state);
    if (shell == nil || ![shell isRunning]) {
        return 0;
    }
    dispatch_async(dispatch_get_main_queue(), ^{
        [shell reloadWebView];
    });
    return 1;
}

int rolecall_open_external(rolecall_app_state *state, const char *uri) {
    RolecallShell *shell = shell_of(state);
    if (shell == nil || uri == NULL || uri[0] == '\0' || ![shell isRunning]) {
        return 0;
    }
    NSString *target = string_or_empty(uri);
    dispatch_async(dispatch_get_main_queue(), ^{
        [shell openExternal:target];
    });
    return 1;
}

int rolecall_set_appearance(rolecall_app_state *state, int appearance) {
    RolecallShell *shell = shell_of(state);
    if (shell == nil || ![shell isRunning]) {
        return 0;
    }
    dispatch_async(dispatch_get_main_queue(), ^{
        [shell setAppearanceMode:appearance];
    });
    return 1;
}

int rolecall_pick_folder(rolecall_app_state *state, const char *title, const char *initial, uint64_t req_id) {
    RolecallShell *shell = shell_of(state);
    if (shell == nil || ![shell isRunning]) {
        return 0;
    }
    NSString *titleStr = string_or_empty(title);
    NSString *initialStr = string_or_empty(initial);
    dispatch_async(dispatch_get_main_queue(), ^{
        [shell pickFolderWithTitle:titleStr initial:initialStr reqID:req_id];
    });
    return 1;
}

int rolecall_confirm(rolecall_app_state *state, const char *message, const char *detail, const char *accept, uint64_t req_id) {
    RolecallShell *shell = shell_of(state);
    if (shell == nil || ![shell isRunning]) {
        return 0;
    }
    NSString *messageStr = string_or_empty(message);
    NSString *detailStr = string_or_empty(detail);
    NSString *acceptStr = string_or_empty(accept);
    dispatch_async(dispatch_get_main_queue(), ^{
        [shell confirmMessage:messageStr detail:detailStr accept:acceptStr reqID:req_id];
    });
    return 1;
}

void rolecall_cancel_pick(rolecall_app_state *state, uint64_t req_id) {
    RolecallShell *shell = shell_of(state);
    if (shell == nil) {
        return;
    }
    dispatch_async(dispatch_get_main_queue(), ^{
        [shell cancelPick:req_id];
    });
}
