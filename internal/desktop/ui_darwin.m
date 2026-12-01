#import <Cocoa/Cocoa.h>
#include "ui_darwin.h"
#include "bridge_darwin.h"
#include <stdlib.h>

static volatile BOOL g_wb_hud_enabled = YES;

void wb_hud_set_enabled(bool enabled) {
    g_wb_hud_enabled = enabled ? YES : NO;
    if (!g_wb_hud_enabled) {
        wb_hud_hide();
    }
}

bool wb_hud_is_enabled(void) {
    return g_wb_hud_enabled ? true : false;
}

@interface WBFlippedView : NSView
@end

@implementation WBFlippedView
- (BOOL)isFlipped { return YES; }
@end

@interface WBControlCenterController : NSObject <NSWindowDelegate>
@property (strong) NSWindow* window;
@property (strong) NSTimer* refreshTimer;

// Header
@property (strong) NSTextField* versionBadge;
@property (strong) NSTextField* toastLabel;

// Module 1: Status & Permissions
@property (strong) NSView* transportDot;
@property (strong) NSTextField* transportLabel;
@property (strong) NSView* axDot;
@property (strong) NSTextField* axLabel;
@property (strong) NSView* screenDot;
@property (strong) NSTextField* screenLabel;
@property (strong) NSView* cdpDot;
@property (strong) NSTextField* cdpLabel;

// Module 2: Safety & Scope
@property (strong) NSButton* anyAppCheck;
@property (strong) NSButton* hudCheck;

// Module 3: 1-Click Gemini / MCP Setup
@property (strong) NSTextField* binaryPathLabel;
@property (strong) NSTextField* configPathLabel;

// Module 4: Live Audit Activity
@property (strong) NSTextView* auditTextView;

// Cached state values
@property (copy) NSString* cachedGeminiCmd;
@property (copy) NSString* cachedMcpJson;
@property (copy) NSString* cachedRuntimeDir;
@property (copy) NSString* cachedLogFile;

- (void)showAndActivate;
- (void)refreshState;
@end

@implementation WBControlCenterController

- (NSView*)makeCardAtRect:(NSRect)rect title:(NSString*)title {
    WBFlippedView* card = [[WBFlippedView alloc] initWithFrame:rect];
    card.wantsLayer = YES;
    card.layer.cornerRadius = 10.0;
    card.layer.borderWidth = 1.0;
    card.layer.borderColor = [[NSColor separatorColor] CGColor];
    card.layer.backgroundColor = [[NSColor controlBackgroundColor] CGColor];

    NSTextField* titleField = [NSTextField labelWithString:title];
    titleField.font = [NSFont systemFontOfSize:13 weight:NSFontWeightSemibold];
    titleField.textColor = [NSColor labelColor];
    titleField.frame = NSMakeRect(16, 12, rect.size.width - 32, 18);
    [card addSubview:titleField];
    return card;
}

- (NSView*)makeDotAtX:(CGFloat)x y:(CGFloat)y {
    NSView* dot = [[NSView alloc] initWithFrame:NSMakeRect(x, y, 9, 9)];
    dot.wantsLayer = YES;
    dot.layer.cornerRadius = 4.5;
    dot.layer.backgroundColor = [[NSColor systemGrayColor] CGColor];
    return dot;
}

- (void)setDot:(NSView*)dot color:(NSColor*)color {
    dot.layer.backgroundColor = [color CGColor];
}

- (void)showToast:(NSString*)msg {
    self.toastLabel.stringValue = msg ?: @"";
    self.toastLabel.hidden = (msg.length == 0);
    __weak typeof(self) weakSelf = self;
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(2200 * NSEC_PER_MSEC)), dispatch_get_main_queue(), ^{
        if ([weakSelf.toastLabel.stringValue isEqualToString:msg]) {
            weakSelf.toastLabel.stringValue = @"";
            weakSelf.toastLabel.hidden = YES;
        }
    });
}

- (void)buildWindowIfNeeded {
    if (self.window) return;

    CGFloat W = 640.0;
    CGFloat H = 688.0;
    NSRect frame = NSMakeRect(0, 0, W, H);
    NSWindowStyleMask style = NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskMiniaturizable;
    NSWindow* win = [[NSWindow alloc] initWithContentRect:frame styleMask:style backing:NSBackingStoreBuffered defer:NO];
    win.title = @"Workbench 控制中心";
    win.releasedWhenClosed = NO;
    win.delegate = self;
    [win center];

    WBFlippedView* root = [[WBFlippedView alloc] initWithFrame:frame];
    win.contentView = root;

    // Header
    NSTextField* heading = [NSTextField labelWithString:@"Workbench"];
    heading.font = [NSFont systemFontOfSize:22 weight:NSFontWeightBold];
    heading.textColor = [NSColor labelColor];
    heading.frame = NSMakeRect(20, 16, 150, 28);
    [root addSubview:heading];

    self.versionBadge = [NSTextField labelWithString:@"v0.5.0"];
    self.versionBadge.font = [NSFont monospacedSystemFontOfSize:11 weight:NSFontWeightMedium];
    self.versionBadge.textColor = [NSColor secondaryLabelColor];
    self.versionBadge.frame = NSMakeRect(156, 23, 80, 18);
    [root addSubview:self.versionBadge];

    NSTextField* sub = [NSTextField labelWithString:@"独立本地 MCP 与桌面能力伴侣 · 随时可查看状态与急停"];
    sub.font = [NSFont systemFontOfSize:12 weight:NSFontWeightRegular];
    sub.textColor = [NSColor secondaryLabelColor];
    sub.frame = NSMakeRect(20, 44, 420, 18);
    [root addSubview:sub];

    self.toastLabel = [NSTextField labelWithString:@""];
    self.toastLabel.font = [NSFont systemFontOfSize:12 weight:NSFontWeightMedium];
    self.toastLabel.textColor = [NSColor systemGreenColor];
    self.toastLabel.alignment = NSTextAlignmentRight;
    self.toastLabel.frame = NSMakeRect(340, 22, 188, 18);
    self.toastLabel.hidden = YES;
    [root addSubview:self.toastLabel];

    NSButton* refreshBtn = [NSButton buttonWithTitle:@"刷新状态" target:self action:@selector(onRefreshClick:)];
    refreshBtn.bezelStyle = NSBezelStyleRounded;
    refreshBtn.frame = NSMakeRect(W - 104, 18, 84, 28);
    [root addSubview:refreshBtn];

    // Module 1: Status & Permissions
    NSView* card1 = [self makeCardAtRect:NSMakeRect(20, 74, W - 40, 146) title:@"1. 运行状态与系统权限"];
    [root addSubview:card1];

    self.transportDot = [self makeDotAtX:18 y:44];
    self.transportLabel = [NSTextField labelWithString:@"本地通信通道：检测中..."];
    self.transportLabel.font = [NSFont systemFontOfSize:12.5];
    self.transportLabel.frame = NSMakeRect(36, 39, 430, 18);
    [card1 addSubview:self.transportDot];
    [card1 addSubview:self.transportLabel];

    self.axDot = [self makeDotAtX:18 y:71];
    self.axLabel = [NSTextField labelWithString:@"辅助功能权限 (Accessibility)：检测中..."];
    self.axLabel.font = [NSFont systemFontOfSize:12.5];
    self.axLabel.frame = NSMakeRect(36, 66, 430, 18);
    NSButton* axBtn = [NSButton buttonWithTitle:@"前往设置" target:self action:@selector(onOpenAXSettings:)];
    axBtn.bezelStyle = NSBezelStyleRounded;
    axBtn.controlSize = NSControlSizeSmall;
    axBtn.frame = NSMakeRect(W - 134, 63, 78, 22);
    [card1 addSubview:self.axDot];
    [card1 addSubview:self.axLabel];
    [card1 addSubview:axBtn];

    self.screenDot = [self makeDotAtX:18 y:98];
    self.screenLabel = [NSTextField labelWithString:@"屏幕录制权限 (Screen Recording)：检测中..."];
    self.screenLabel.font = [NSFont systemFontOfSize:12.5];
    self.screenLabel.frame = NSMakeRect(36, 93, 430, 18);
    NSButton* scrBtn = [NSButton buttonWithTitle:@"前往设置" target:self action:@selector(onOpenScreenSettings:)];
    scrBtn.bezelStyle = NSBezelStyleRounded;
    scrBtn.controlSize = NSControlSizeSmall;
    scrBtn.frame = NSMakeRect(W - 134, 90, 78, 22);
    [card1 addSubview:self.screenDot];
    [card1 addSubview:self.screenLabel];
    [card1 addSubview:scrBtn];

    self.cdpDot = [self makeDotAtX:18 y:123];
    self.cdpLabel = [NSTextField labelWithString:@"Chrome 调试端口 (127.0.0.1:9222)：检测中..."];
    self.cdpLabel.font = [NSFont systemFontOfSize:12.5];
    self.cdpLabel.frame = NSMakeRect(36, 118, 520, 18);
    [card1 addSubview:self.cdpDot];
    [card1 addSubview:self.cdpLabel];

    // Module 2: Safety & Scope
    NSView* card2 = [self makeCardAtRect:NSMakeRect(20, 232, W - 40, 114) title:@"2. 安全范围与紧急停止"];
    [root addSubview:card2];

    self.anyAppCheck = [NSButton checkboxWithTitle:@"允许控制本机任意应用 (permissions.anyApp)" target:self action:@selector(onToggleAnyApp:)];
    self.anyAppCheck.font = [NSFont systemFontOfSize:12.5];
    self.anyAppCheck.frame = NSMakeRect(16, 40, 390, 22);
    [card2 addSubview:self.anyAppCheck];

    self.hudCheck = [NSButton checkboxWithTitle:@"AI 操控时显示顶部悬浮状态条与点击高亮" target:self action:@selector(onToggleHUD:)];
    self.hudCheck.font = [NSFont systemFontOfSize:12.5];
    self.hudCheck.frame = NSMakeRect(16, 70, 390, 22);
    [card2 addSubview:self.hudCheck];

    NSButton* stopBtn = [NSButton buttonWithTitle:@"立即急停 (Stop All)" target:self action:@selector(onEmergencyStop:)];
    stopBtn.bezelStyle = NSBezelStyleRounded;
    if (@available(macOS 11.0, *)) {
        stopBtn.hasDestructiveAction = YES;
        stopBtn.bezelColor = [NSColor systemRedColor];
    }
    stopBtn.frame = NSMakeRect(W - 210, 48, 154, 34);
    [card2 addSubview:stopBtn];

    // Module 3: 1-Click Gemini / MCP Setup
    NSView* card3 = [self makeCardAtRect:NSMakeRect(20, 358, W - 40, 122) title:@"3. 一键接入 Gemini / MCP 客户端"];
    [root addSubview:card3];

    self.binaryPathLabel = [NSTextField labelWithString:@"程序路径：-"];
    self.binaryPathLabel.font = [NSFont monospacedSystemFontOfSize:11 weight:NSFontWeightRegular];
    self.binaryPathLabel.textColor = [NSColor secondaryLabelColor];
    self.binaryPathLabel.selectable = YES;
    self.binaryPathLabel.lineBreakMode = NSLineBreakByTruncatingMiddle;
    self.binaryPathLabel.frame = NSMakeRect(16, 38, W - 72, 16);
    [card3 addSubview:self.binaryPathLabel];

    self.configPathLabel = [NSTextField labelWithString:@"配置文件：-"];
    self.configPathLabel.font = [NSFont monospacedSystemFontOfSize:11 weight:NSFontWeightRegular];
    self.configPathLabel.textColor = [NSColor secondaryLabelColor];
    self.configPathLabel.selectable = YES;
    self.configPathLabel.lineBreakMode = NSLineBreakByTruncatingMiddle;
    self.configPathLabel.frame = NSMakeRect(16, 58, W - 72, 16);
    [card3 addSubview:self.configPathLabel];

    NSButton* copyGeminiBtn = [NSButton buttonWithTitle:@"复制 Gemini MCP 参数" target:self action:@selector(onCopyGeminiConfig:)];
    copyGeminiBtn.bezelStyle = NSBezelStyleRounded;
    copyGeminiBtn.frame = NSMakeRect(16, 82, 178, 28);
    [card3 addSubview:copyGeminiBtn];

    NSButton* copyJsonBtn = [NSButton buttonWithTitle:@"复制 Claude / Cursor JSON" target:self action:@selector(onCopyMcpJson:)];
    copyJsonBtn.bezelStyle = NSBezelStyleRounded;
    copyJsonBtn.frame = NSMakeRect(204, 82, 198, 28);
    [card3 addSubview:copyJsonBtn];

    NSButton* openDirBtn = [NSButton buttonWithTitle:@"打开数据目录" target:self action:@selector(onOpenRuntimeDir:)];
    openDirBtn.bezelStyle = NSBezelStyleRounded;
    openDirBtn.frame = NSMakeRect(412, 82, 116, 28);
    [card3 addSubview:openDirBtn];

    // Module 4: Live Audit Activity
    NSView* card4 = [self makeCardAtRect:NSMakeRect(20, 492, W - 40, 176) title:@"4. 实时操作审计（最近 20 条）"];
    [root addSubview:card4];

    NSButton* openLogBtn = [NSButton buttonWithTitle:@"打开完整日志" target:self action:@selector(onOpenLogFile:)];
    openLogBtn.bezelStyle = NSBezelStyleRounded;
    openLogBtn.controlSize = NSControlSizeSmall;
    openLogBtn.frame = NSMakeRect(W - 156, 9, 100, 22);
    [card4 addSubview:openLogBtn];

    NSScrollView* scroll = [[NSScrollView alloc] initWithFrame:NSMakeRect(16, 38, W - 72, 124)];
    scroll.hasVerticalScroller = YES;
    scroll.borderType = NSBezelBorder;

    NSTextView* tv = [[NSTextView alloc] initWithFrame:NSMakeRect(0, 0, W - 90, 124)];
    tv.editable = NO;
    tv.selectable = YES;
    tv.font = [NSFont monospacedSystemFontOfSize:11 weight:NSFontWeightRegular];
    tv.textColor = [NSColor labelColor];
    tv.backgroundColor = [NSColor textBackgroundColor];
    tv.autoresizingMask = NSViewWidthSizable;
    scroll.documentView = tv;
    [card4 addSubview:scroll];
    self.auditTextView = tv;

    self.window = win;
}

- (void)showAndActivate {
    [self buildWindowIfNeeded];
    [self refreshState];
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
    free(raw);

    NSDictionary* st = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
    if (![st isKindOfClass:[NSDictionary class]]) return;

    NSString* ver = st[@"version"] ?: @"0.5.0";
    self.versionBadge.stringValue = [NSString stringWithFormat:@"v%@", ver];

    NSString* transport = st[@"transport"] ?: @"file_queue";
    if ([transport isEqualToString:@"uds"]) {
        [self setDot:self.transportDot color:[NSColor systemGreenColor]];
        self.transportLabel.stringValue = @"本地通信通道：UDS 亚毫秒直连 (desktop.sock)";
    } else {
        [self setDot:self.transportDot color:[NSColor systemOrangeColor]];
        self.transportLabel.stringValue = @"本地通信通道：文件队列兼容模式 (file_queue)";
    }

    BOOL ax = [st[@"accessibility"] boolValue];
    [self setDot:self.axDot color:(ax ? [NSColor systemGreenColor] : [NSColor systemRedColor])];
    self.axLabel.stringValue = ax ? @"辅助功能权限 (Accessibility)：已授权" : @"辅助功能权限 (Accessibility)：未授权（请在系统设置中勾选 Workbench）";

    BOOL scr = [st[@"screenCapture"] boolValue];
    [self setDot:self.screenDot color:(scr ? [NSColor systemGreenColor] : [NSColor systemOrangeColor])];
    self.screenLabel.stringValue = scr ? @"屏幕录制权限 (Screen Recording)：已授权" : @"屏幕录制权限 (Screen Recording)：未授权（截图与 OCR 需要此权限）";

    BOOL cdp = [st[@"chromeCDP"] boolValue];
    [self setDot:self.cdpDot color:(cdp ? [NSColor systemGreenColor] : [NSColor systemGrayColor])];
    self.cdpLabel.stringValue = cdp ? @"Chrome 调试端口 (127.0.0.1:9222)：已连接" : @"Chrome 调试端口 (127.0.0.1:9222)：未检测到（按需开启）";

    BOOL anyApp = [st[@"anyApp"] boolValue];
    self.anyAppCheck.state = anyApp ? NSControlStateValueOn : NSControlStateValueOff;

    BOOL hud = [st[@"hudEnabled"] boolValue];
    self.hudCheck.state = hud ? NSControlStateValueOn : NSControlStateValueOff;

    NSString* binPath = st[@"binaryPath"] ?: @"-";
    NSString* cfgPath = st[@"configPath"] ?: @"-";
    self.binaryPathLabel.stringValue = [NSString stringWithFormat:@"程序路径：%@", binPath];
    self.configPathLabel.stringValue = [NSString stringWithFormat:@"配置文件：%@", cfgPath];

    self.cachedGeminiCmd = st[@"geminiMcpCopy"] ?: @"";
    self.cachedMcpJson = st[@"mcpJsonSnippet"] ?: @"";
    self.cachedRuntimeDir = st[@"runtimeDir"] ?: @"";
    self.cachedLogFile = st[@"logFile"] ?: @"";

    NSArray* lines = st[@"auditLines"];
    if ([lines isKindOfClass:[NSArray class]] && lines.count > 0) {
        self.auditTextView.string = [lines componentsJoinedByString:@"\n"];
    } else {
        self.auditTextView.string = @"暂无审计记录。调用 Workbench 工具后将在此实时显示。";
    }
}

- (void)onRefreshClick:(id)sender {
    [self refreshState];
    [self showToast:@"状态已刷新"];
}

- (void)onOpenAXSettings:(id)sender {
    NSURL* url = [NSURL URLWithString:@"x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility"];
    [[NSWorkspace sharedWorkspace] openURL:url];
}

- (void)onOpenScreenSettings:(id)sender {
    NSURL* url = [NSURL URLWithString:@"x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture"];
    [[NSWorkspace sharedWorkspace] openURL:url];
}

- (void)onToggleAnyApp:(id)sender {
    BOOL enabled = (self.anyAppCheck.state == NSControlStateValueOn);
    wb_go_ui_toggle_any_app(enabled);
    [self showToast:(enabled ? @"已开启任意应用控制" : @"已切换为白名单模式")];
}

- (void)onToggleHUD:(id)sender {
    BOOL enabled = (self.hudCheck.state == NSControlStateValueOn);
    wb_go_ui_toggle_hud(enabled);
    [self showToast:(enabled ? @"已开启悬浮状态条" : @"已关闭悬浮状态条")];
}

- (void)onEmergencyStop:(id)sender {
    wb_go_ui_emergency_stop();
    [self showToast:@"已触发全局急停"];
    [self refreshState];
}

- (void)copyText:(NSString*)text toast:(NSString*)toast {
    if (!text || text.length == 0) return;
    NSPasteboard* pb = [NSPasteboard generalPasteboard];
    [pb clearContents];
    [pb setString:text forType:NSPasteboardTypeString];
    [self showToast:toast];
}

- (void)onCopyGeminiConfig:(id)sender {
    [self copyText:self.cachedGeminiCmd toast:@"已复制 Gemini MCP 参数"];
}

- (void)onCopyMcpJson:(id)sender {
    [self copyText:self.cachedMcpJson toast:@"已复制 MCP JSON 配置"];
}

- (void)onOpenRuntimeDir:(id)sender {
    if (self.cachedRuntimeDir.length > 0) {
        [[NSWorkspace sharedWorkspace] openURL:[NSURL fileURLWithPath:self.cachedRuntimeDir]];
    }
}

- (void)onOpenLogFile:(id)sender {
    if (self.cachedLogFile.length > 0) {
        [[NSWorkspace sharedWorkspace] openURL:[NSURL fileURLWithPath:self.cachedLogFile]];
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
        btn.toolTip = @"Workbench 控制中心";
    }

    NSMenu* menu = [[NSMenu alloc] initWithTitle:@"Workbench"];
    menu.delegate = self;

    NSMenuItem* openItem = [[NSMenuItem alloc] initWithTitle:@"打开控制中心" action:@selector(onOpenControlCenter:) keyEquivalent:@""];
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
    [self.controller onOpenRuntimeDir:sender];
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
