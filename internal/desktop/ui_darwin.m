#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>
#include "ui_darwin.h"
#include "bridge_darwin.h"
#include <stdlib.h>

static volatile BOOL g_wb_hud_enabled = YES;
static NSString* g_wb_ui_html = nil;

void wb_hud_set_enabled(bool enabled) {
    g_wb_hud_enabled = enabled ? YES : NO;
    if (!g_wb_hud_enabled) {
        wb_hud_hide();
    }
}

bool wb_hud_is_enabled(void) {
    return g_wb_hud_enabled ? true : false;
}

void wb_ui_set_html(const char* html) {
    if (!html) return;
    g_wb_ui_html = [NSString stringWithUTF8String:html];
}

static NSString* wb_json_quote(NSString* str) {
    NSData* d = [NSJSONSerialization dataWithJSONObject:(str ?: @"")
                                                options:NSJSONWritingFragmentsAllowed
                                                  error:nil];
    if (!d) return @"\"\"";
    return [[NSString alloc] initWithData:d encoding:NSUTF8StringEncoding] ?: @"\"\"";
}

@interface WBControlCenterController : NSObject <NSWindowDelegate, WKScriptMessageHandler, WKNavigationDelegate>
@property (strong) NSWindow* window;
@property (strong) WKWebView* webView;
@property (strong) NSTimer* refreshTimer;
@property (copy) NSString* cachedRuntimeDir;
@property (copy) NSString* cachedSkillsDir;
@property (copy) NSString* cachedConfigPath;
@property (copy) NSString* cachedLogFile;

- (void)showAndActivate;
- (void)refreshState;
@end

@implementation WBControlCenterController

- (void)evalJS:(NSString*)js {
    if (!self.webView || js.length == 0) return;
    dispatch_async(dispatch_get_main_queue(), ^{
        [self.webView evaluateJavaScript:js completionHandler:nil];
    });
}

- (void)evalCall:(NSString*)fnName jsonCString:(char*)raw {
    if (!raw) return;
    NSString* jsonStr = [NSString stringWithUTF8String:raw];
    free(raw);
    if (!jsonStr) return;
    [self evalJS:[NSString stringWithFormat:@"%@(%@);", fnName, jsonStr]];
}

- (void)showToast:(NSString*)msg isError:(BOOL)isError {
    NSString* quoted = wb_json_quote(msg);
    [self evalJS:[NSString stringWithFormat:@"showToast(%@, %@);", quoted, isError ? @"true" : @"false"]];
}

- (void)buildWindowIfNeeded {
    if (self.window) return;

    NSRect frame = NSMakeRect(0, 0, 940.0, 650.0);
    NSWindowStyleMask style = NSWindowStyleMaskTitled |
                              NSWindowStyleMaskClosable |
                              NSWindowStyleMaskMiniaturizable |
                              NSWindowStyleMaskResizable |
                              NSWindowStyleMaskFullSizeContentView;
    NSWindow* win = [[NSWindow alloc] initWithContentRect:frame
                                                styleMask:style
                                                  backing:NSBackingStoreBuffered
                                                    defer:NO];
    win.title = @"Workbench";
    win.titlebarAppearsTransparent = YES;
    win.titleVisibility = NSWindowTitleHidden;
    win.minSize = NSMakeSize(780.0, 540.0);
    win.releasedWhenClosed = NO;
    win.movableByWindowBackground = NO;
    win.backgroundColor = [NSColor clearColor];
    win.opaque = NO;
    if (@available(macOS 11.0, *)) {
        win.toolbarStyle = NSWindowToolbarStyleUnifiedCompact;
    }
    win.delegate = self;
    [win center];

    // Real native macOS sidebar vibrancy container behind transparent WKWebView
    NSVisualEffectView* effectView = [[NSVisualEffectView alloc] initWithFrame:frame];
    effectView.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
    effectView.material = NSVisualEffectMaterialSidebar;
    effectView.blendingMode = NSVisualEffectBlendingModeBehindWindow;
    effectView.state = NSVisualEffectStateFollowsWindowActiveState;

    WKWebViewConfiguration* cfg = [[WKWebViewConfiguration alloc] init];
    [cfg.userContentController addScriptMessageHandler:self name:@"wb"];

    WKWebView* wv = [[WKWebView alloc] initWithFrame:effectView.bounds configuration:cfg];
    wv.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
    wv.navigationDelegate = self;
    [wv setValue:@NO forKey:@"drawsBackground"];
    [effectView addSubview:wv];

    win.contentView = effectView;

    if (g_wb_ui_html.length > 0) {
        [wv loadHTMLString:g_wb_ui_html baseURL:nil];
    }

    self.webView = wv;
    self.window = win;
}

- (void)webView:(WKWebView*)webView didFinishNavigation:(WKNavigation*)navigation {
    [self refreshState];
    [self reloadSkills];
}

- (void)showAndActivate {
    [self buildWindowIfNeeded];
    [self refreshState];
    [self reloadSkills];
    [self.window makeKeyAndOrderFront:nil];
    if (@available(macOS 14.0, *)) {
        [NSApp activate];
    } else {
        [NSApp activateIgnoringOtherApps:YES];
    }
    if (!self.refreshTimer) {
        self.refreshTimer = [NSTimer scheduledTimerWithTimeInterval:3.0
                                                             target:self
                                                           selector:@selector(refreshState)
                                                           userInfo:nil
                                                            repeats:YES];
    }
}

- (void)windowWillClose:(NSNotification*)notification {
    if (self.refreshTimer) {
        [self.refreshTimer invalidate];
        self.refreshTimer = nil;
    }
}

- (void)refreshState {
    char* raw = wb_go_ui_get_state_json();
    if (!raw) return;
    NSData* data = [NSData dataWithBytes:raw length:strlen(raw)];
    NSString* jsonStr = [[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding];
    free(raw);

    NSDictionary* st = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
    if ([st isKindOfClass:[NSDictionary class]]) {
        self.cachedRuntimeDir = st[@"runtimeDir"] ?: @"";
        self.cachedSkillsDir = st[@"skillsDir"] ?: @"";
        self.cachedConfigPath = st[@"configPath"] ?: @"";
        self.cachedLogFile = st[@"logFile"] ?: @"";
    }
    if (jsonStr.length > 0) {
        [self evalJS:[NSString stringWithFormat:@"renderState(%@);", jsonStr]];
    }
}

- (void)reloadSkills {
    [self evalCall:@"renderSkills" jsonCString:wb_go_ui_list_skills_json()];
}

- (void)userContentController:(WKUserContentController*)userContentController didReceiveScriptMessage:(WKScriptMessage*)message {
    NSDictionary* body = message.body;
    if (![body isKindOfClass:[NSDictionary class]]) return;
    NSString* action = body[@"action"] ?: @"";

    if ([action isEqualToString:@"startWindowDrag"]) {
        NSEvent* evt = [NSApp currentEvent];
        if (evt && self.window) {
            [self.window performWindowDragWithEvent:evt];
        }
    } else if ([action isEqualToString:@"refreshAll"]) {
        [self refreshState];
        [self reloadSkills];
        if ([body[@"notify"] boolValue]) {
            [self showToast:@"状态已刷新" isError:NO];
        }
    } else if ([action isEqualToString:@"readSkill"]) {
        NSString* name = body[@"name"] ?: @"";
        [self evalCall:@"renderSkillDetail" jsonCString:wb_go_ui_read_skill_json((char*)[name UTF8String])];
    } else if ([action isEqualToString:@"toggleSkill"]) {
        NSString* name = body[@"name"] ?: @"";
        BOOL en = [body[@"enabled"] boolValue];
        if (wb_go_ui_toggle_skill((char*)[name UTF8String], en)) {
            [self reloadSkills];
            [self evalCall:@"renderSkillDetail" jsonCString:wb_go_ui_read_skill_json((char*)[name UTF8String])];
            [self showToast:(en ? @"已启用并自动注入 MCP" : @"已停用该 Skill") isError:NO];
        } else {
            [self showToast:@"切换 Skill 状态失败" isError:YES];
        }
    } else if ([action isEqualToString:@"deleteSkill"]) {
        NSString* name = body[@"name"] ?: @"";
        if (wb_go_ui_delete_skill((char*)[name UTF8String])) {
            [self evalJS:[NSString stringWithFormat:@"onSkillDeleted(%@);", wb_json_quote(name)]];
            [self reloadSkills];
            [self showToast:[NSString stringWithFormat:@"已删除 Skill「%@」", name] isError:NO];
        } else {
            [self showToast:@"删除 Skill 失败" isError:YES];
        }
    } else if ([action isEqualToString:@"importLocalSkill"]) {
        NSOpenPanel* panel = [NSOpenPanel openPanel];
        panel.canChooseFiles = YES;
        panel.canChooseDirectories = NO;
        panel.allowsMultipleSelection = NO;
        panel.message = @"选择本地 SKILL.md 文件";
        if ([panel runModal] == NSModalResponseOK && panel.URL) {
            NSString* content = [NSString stringWithContentsOfURL:panel.URL encoding:NSUTF8StringEncoding error:nil];
            if (content.length == 0) {
                [self showToast:@"文件内容为空或不可读取" isError:YES];
                return;
            }
            NSString* fileStem = panel.URL.URLByDeletingPathExtension.lastPathComponent ?: @"";
            NSString* parentName = panel.URL.URLByDeletingLastPathComponent.lastPathComponent ?: @"";
            NSString* fallbackName = ([fileStem.uppercaseString isEqualToString:@"SKILL"] && parentName.length > 0)
                                     ? parentName
                                     : (fileStem.length > 0 ? fileStem : @"custom-skill");
            char* raw = wb_go_ui_install_skill_json((char*)[fallbackName UTF8String], (char*)"", (char*)[content UTF8String]);
            if (raw) {
                NSData* d = [NSData dataWithBytes:raw length:strlen(raw)];
                free(raw);
                NSDictionary* res = [NSJSONSerialization JSONObjectWithData:d options:0 error:nil];
                if ([res isKindOfClass:[NSDictionary class]] && [res[@"ok"] boolValue]) {
                    NSString* name = res[@"skill"][@"name"] ?: fallbackName;
                    [self reloadSkills];
                    [self evalJS:[NSString stringWithFormat:@"onSkillInstalled(%@);", wb_json_quote(name)]];
                    [self showToast:[NSString stringWithFormat:@"已导入 Skill「%@」", name] isError:NO];
                } else {
                    [self showToast:(res[@"error"] ?: @"导入失败") isError:YES];
                }
            }
        }
    } else if ([action isEqualToString:@"previewRemoteSkill"]) {
        NSString* url = [body[@"url"] copy] ?: @"";
        __weak typeof(self) weakSelf = self;
        dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
            char* raw = wb_go_ui_preview_remote_skill_json((char*)[url UTF8String]);
            __strong typeof(weakSelf) strongSelf = weakSelf;
            if (!strongSelf) {
                if (raw) free(raw);
                return;
            }
            [strongSelf evalCall:@"onRemoteSkillPreview" jsonCString:raw];
        });
    } else if ([action isEqualToString:@"installSkill"]) {
        NSString* name = body[@"name"] ?: @"";
        NSString* sourceUrl = body[@"sourceUrl"] ?: @"";
        NSString* content = body[@"content"] ?: @"";
        NSString* toastMsg = body[@"toast"] ?: @"";
        char* raw = wb_go_ui_install_skill_json((char*)[name UTF8String], (char*)[sourceUrl UTF8String], (char*)[content UTF8String]);
        if (raw) {
            NSData* d = [NSData dataWithBytes:raw length:strlen(raw)];
            free(raw);
            NSDictionary* res = [NSJSONSerialization JSONObjectWithData:d options:0 error:nil];
            if ([res isKindOfClass:[NSDictionary class]] && [res[@"ok"] boolValue]) {
                NSString* instName = res[@"skill"][@"name"] ?: name;
                [self reloadSkills];
                if (instName.length > 0) {
                    [self evalJS:[NSString stringWithFormat:@"onSkillInstalled(%@);", wb_json_quote(instName)]];
                }
                NSString* msg = toastMsg.length > 0 ? toastMsg : [NSString stringWithFormat:@"已保存 Skill「%@」", instName];
                [self showToast:msg isError:NO];
            } else {
                [self showToast:(res[@"error"] ?: @"保存失败") isError:YES];
            }
        }
    } else if ([action isEqualToString:@"openSkillsDir"]) {
        if (self.cachedSkillsDir.length > 0) {
            [[NSFileManager defaultManager] createDirectoryAtPath:self.cachedSkillsDir withIntermediateDirectories:YES attributes:nil error:nil];
            [[NSWorkspace sharedWorkspace] openURL:[NSURL fileURLWithPath:self.cachedSkillsDir]];
        }
    } else if ([action isEqualToString:@"toggleAnyApp"]) {
        BOOL en = [body[@"enabled"] boolValue];
        wb_go_ui_toggle_any_app(en);
        [self showToast:(en ? @"已开启任意应用控制" : @"已切换为白名单模式") isError:NO];
        [self refreshState];
    } else if ([action isEqualToString:@"toggleHud"]) {
        BOOL en = [body[@"enabled"] boolValue];
        wb_go_ui_toggle_hud(en);
        [self showToast:(en ? @"已开启悬浮状态条" : @"已关闭悬浮状态条") isError:NO];
        [self refreshState];
    } else if ([action isEqualToString:@"emergencyStop"]) {
        wb_go_ui_emergency_stop();
        [self showToast:@"已触发全局急停，所有操控任务已中止" isError:NO];
        [self refreshState];
    } else if ([action isEqualToString:@"openAxSettings"]) {
        [[NSWorkspace sharedWorkspace] openURL:[NSURL URLWithString:@"x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility"]];
    } else if ([action isEqualToString:@"openScreenSettings"]) {
        [[NSWorkspace sharedWorkspace] openURL:[NSURL URLWithString:@"x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture"]];
    } else if ([action isEqualToString:@"openRuntimeDir"]) {
        if (self.cachedRuntimeDir.length > 0) {
            [[NSWorkspace sharedWorkspace] openURL:[NSURL fileURLWithPath:self.cachedRuntimeDir]];
        }
    } else if ([action isEqualToString:@"openConfigFile"]) {
        if (self.cachedConfigPath.length > 0) {
            [[NSWorkspace sharedWorkspace] openURL:[NSURL fileURLWithPath:self.cachedConfigPath]];
        }
    } else if ([action isEqualToString:@"openLogFile"]) {
        if (self.cachedLogFile.length > 0) {
            [[NSWorkspace sharedWorkspace] openURL:[NSURL fileURLWithPath:self.cachedLogFile]];
        }
    } else if ([action isEqualToString:@"copyText"]) {
        NSString* text = body[@"text"] ?: @"";
        NSString* msg = body[@"msg"] ?: @"已复制到剪贴板";
        if (text.length > 0) {
            NSPasteboard* pb = [NSPasteboard generalPasteboard];
            [pb clearContents];
            [pb setString:text forType:NSPasteboardTypeString];
            [self showToast:msg isError:NO];
        }
    }
}

@end

@interface WBAppDelegate : NSObject <NSApplicationDelegate, NSMenuDelegate>
@property (strong) NSStatusItem* statusItem;
@property (strong) NSMenuItem* summaryMenuItem;
@property (strong) WBControlCenterController* controller;
@end

@implementation WBAppDelegate

- (void)setupStatusBar {
    self.controller = [[WBControlCenterController alloc] init];
    self.statusItem = [[NSStatusBar systemStatusBar] statusItemWithLength:NSVariableStatusItemLength];

    NSStatusBarButton* btn = self.statusItem.button;
    if (btn) {
        NSImage* icon = nil;
        if (@available(macOS 11.0, *)) {
            icon = [NSImage imageWithSystemSymbolName:@"terminal.fill" accessibilityDescription:@"Workbench"];
        }
        if (icon) {
            icon.template = YES;
            btn.image = icon;
        } else {
            btn.title = @"WB";
        }
        btn.toolTip = @"Workbench";
    }

    NSMenu* menu = [[NSMenu alloc] initWithTitle:@"Workbench"];
    menu.delegate = self;

    NSMenuItem* openItem = [[NSMenuItem alloc] initWithTitle:@"打开 Workbench 控制中心" action:@selector(onOpenControlCenter:) keyEquivalent:@""];
    openItem.target = self;
    [menu addItem:openItem];

    [menu addItem:[NSMenuItem separatorItem]];

    self.summaryMenuItem = [[NSMenuItem alloc] initWithTitle:@"状态检测中..." action:nil keyEquivalent:@""];
    self.summaryMenuItem.enabled = NO;
    [menu addItem:self.summaryMenuItem];

    [menu addItem:[NSMenuItem separatorItem]];

    NSMenuItem* stopItem = [[NSMenuItem alloc] initWithTitle:@"立即急停 (Stop All)" action:@selector(onMenuStopAll:) keyEquivalent:@""];
    stopItem.target = self;
    [menu addItem:stopItem];

    NSMenuItem* dirItem = [[NSMenuItem alloc] initWithTitle:@"打开数据目录" action:@selector(onMenuOpenDir:) keyEquivalent:@""];
    dirItem.target = self;
    [menu addItem:dirItem];

    self.statusItem.menu = menu;
}

- (void)menuWillOpen:(NSMenu*)menu {
    BOOL ax = wb_ax_is_trusted();
    BOOL scr = wb_screen_capture_preflight();
    self.summaryMenuItem.title = [NSString stringWithFormat:@"运行中 · 辅助功能 %@ · 录屏 %@",
                                  ax ? @"✓" : @"✗", scr ? @"✓" : @"✗"];
}

- (void)onOpenControlCenter:(id)sender {
    [self.controller showAndActivate];
}

- (void)onMenuStopAll:(id)sender {
    wb_go_ui_emergency_stop();
}

- (void)onMenuOpenDir:(id)sender {
    [self.controller refreshState];
    if (self.controller.cachedRuntimeDir.length > 0) {
        [[NSWorkspace sharedWorkspace] openURL:[NSURL fileURLWithPath:self.controller.cachedRuntimeDir]];
    }
}

- (BOOL)applicationShouldHandleReopen:(NSApplication*)sender hasVisibleWindows:(BOOL)flag {
    [self.controller showAndActivate];
    return YES;
}

@end

static WBAppDelegate* g_wb_app_delegate = nil;

void wb_ui_setup(void) {
    @autoreleasepool {
        if (!g_wb_app_delegate) {
            g_wb_app_delegate = [[WBAppDelegate alloc] init];
            [NSApp setDelegate:g_wb_app_delegate];
            [g_wb_app_delegate setupStatusBar];
        }
    }
}

void wb_ui_show_window(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        @autoreleasepool {
            if (!g_wb_app_delegate) {
                wb_ui_setup();
            }
            [g_wb_app_delegate.controller showAndActivate];
        }
    });
}
