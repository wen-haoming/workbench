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

@interface WBControlCenterController : NSObject <NSWindowDelegate, NSTabViewDelegate, NSTableViewDataSource, NSTableViewDelegate>
@property (strong) NSWindow* window;
@property (strong) NSTabView* tabView;
@property (strong) NSTimer* refreshTimer;

// Header
@property (strong) NSTextField* versionBadge;
@property (strong) NSTextField* toastLabel;

// Tab 1: Overview & Permissions
@property (strong) NSView* transportDot;
@property (strong) NSTextField* transportLabel;
@property (strong) NSView* axDot;
@property (strong) NSTextField* axLabel;
@property (strong) NSView* screenDot;
@property (strong) NSTextField* screenLabel;
@property (strong) NSView* cdpDot;
@property (strong) NSTextField* cdpLabel;
@property (strong) NSButton* anyAppCheck;
@property (strong) NSButton* hudCheck;
@property (strong) NSTextField* binaryPathLabel;
@property (strong) NSTextField* configPathLabel;
@property (strong) NSTextView* auditTextView;

// Tab 2: Session Vault
@property (strong) NSSearchField* sessionSearchField;
@property (strong) NSTableView* sessionTable;
@property (strong) NSTextView* sessionPreviewView;
@property (strong) NSArray<NSDictionary*>* sessionsList;
@property (copy) NSString* selectedSessionID;
@property (copy) NSString* selectedSessionMarkdown;

// Tab 3: Skill Hub
@property (strong) NSTableView* skillTable;
@property (strong) NSTextView* skillPreviewView;
@property (strong) NSButton* skillToggleBtn;
@property (strong) NSArray<NSDictionary*>* skillsList;
@property (copy) NSString* selectedSkillName;
@property (assign) BOOL selectedSkillEnabled;

// Cached paths
@property (copy) NSString* cachedGeminiCmd;
@property (copy) NSString* cachedMcpJson;
@property (copy) NSString* cachedRuntimeDir;
@property (copy) NSString* cachedSessionsDir;
@property (copy) NSString* cachedSkillsDir;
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

- (void)buildOverviewTab:(NSTabViewItem*)item width:(CGFloat)W height:(CGFloat)H {
    WBFlippedView* view = [[WBFlippedView alloc] initWithFrame:NSMakeRect(0, 0, W, H)];
    CGFloat innerW = W - 24;

    // Card 1: Status & Permissions
    NSView* card1 = [self makeCardAtRect:NSMakeRect(12, 8, innerW, 146) title:@"1. 运行状态与系统权限"];
    [view addSubview:card1];

    self.transportDot = [self makeDotAtX:18 y:44];
    self.transportLabel = [NSTextField labelWithString:@"本地通信通道：检测中..."];
    self.transportLabel.font = [NSFont systemFontOfSize:12.5];
    self.transportLabel.frame = NSMakeRect(36, 39, innerW - 140, 18);
    [card1 addSubview:self.transportDot];
    [card1 addSubview:self.transportLabel];

    self.axDot = [self makeDotAtX:18 y:71];
    self.axLabel = [NSTextField labelWithString:@"辅助功能权限 (Accessibility)：检测中..."];
    self.axLabel.font = [NSFont systemFontOfSize:12.5];
    self.axLabel.frame = NSMakeRect(36, 66, innerW - 140, 18);
    NSButton* axBtn = [NSButton buttonWithTitle:@"前往设置" target:self action:@selector(onOpenAXSettings:)];
    axBtn.bezelStyle = NSBezelStyleRounded;
    axBtn.controlSize = NSControlSizeSmall;
    axBtn.frame = NSMakeRect(innerW - 94, 63, 78, 22);
    [card1 addSubview:self.axDot];
    [card1 addSubview:self.axLabel];
    [card1 addSubview:axBtn];

    self.screenDot = [self makeDotAtX:18 y:98];
    self.screenLabel = [NSTextField labelWithString:@"屏幕录制权限 (Screen Recording)：检测中..."];
    self.screenLabel.font = [NSFont systemFontOfSize:12.5];
    self.screenLabel.frame = NSMakeRect(36, 93, innerW - 140, 18);
    NSButton* scrBtn = [NSButton buttonWithTitle:@"前往设置" target:self action:@selector(onOpenScreenSettings:)];
    scrBtn.bezelStyle = NSBezelStyleRounded;
    scrBtn.controlSize = NSControlSizeSmall;
    scrBtn.frame = NSMakeRect(innerW - 94, 90, 78, 22);
    [card1 addSubview:self.screenDot];
    [card1 addSubview:self.screenLabel];
    [card1 addSubview:scrBtn];

    self.cdpDot = [self makeDotAtX:18 y:123];
    self.cdpLabel = [NSTextField labelWithString:@"Chrome 调试端口 (127.0.0.1:9222)：检测中..."];
    self.cdpLabel.font = [NSFont systemFontOfSize:12.5];
    self.cdpLabel.frame = NSMakeRect(36, 118, innerW - 60, 18);
    [card1 addSubview:self.cdpDot];
    [card1 addSubview:self.cdpLabel];

    // Card 2: Safety & Scope
    NSView* card2 = [self makeCardAtRect:NSMakeRect(12, 166, innerW, 112) title:@"2. 安全范围与紧急停止"];
    [view addSubview:card2];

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
    stopBtn.frame = NSMakeRect(innerW - 170, 48, 154, 34);
    [card2 addSubview:stopBtn];

    // Card 3: 1-Click Gemini / MCP Setup
    NSView* card3 = [self makeCardAtRect:NSMakeRect(12, 290, innerW, 122) title:@"3. 一键接入 Gemini / MCP 客户端"];
    [view addSubview:card3];

    self.binaryPathLabel = [NSTextField labelWithString:@"程序路径：-"];
    self.binaryPathLabel.font = [NSFont monospacedSystemFontOfSize:11 weight:NSFontWeightRegular];
    self.binaryPathLabel.textColor = [NSColor secondaryLabelColor];
    self.binaryPathLabel.selectable = YES;
    self.binaryPathLabel.lineBreakMode = NSLineBreakByTruncatingMiddle;
    self.binaryPathLabel.frame = NSMakeRect(16, 38, innerW - 32, 16);
    [card3 addSubview:self.binaryPathLabel];

    self.configPathLabel = [NSTextField labelWithString:@"配置文件：-"];
    self.configPathLabel.font = [NSFont monospacedSystemFontOfSize:11 weight:NSFontWeightRegular];
    self.configPathLabel.textColor = [NSColor secondaryLabelColor];
    self.configPathLabel.selectable = YES;
    self.configPathLabel.lineBreakMode = NSLineBreakByTruncatingMiddle;
    self.configPathLabel.frame = NSMakeRect(16, 58, innerW - 32, 16);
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

    // Card 4: Live Audit Activity
    NSView* card4 = [self makeCardAtRect:NSMakeRect(12, 424, innerW, H - 436) title:@"4. 实时操作审计（最近 20 条）"];
    [view addSubview:card4];

    NSButton* openLogBtn = [NSButton buttonWithTitle:@"打开完整日志" target:self action:@selector(onOpenLogFile:)];
    openLogBtn.bezelStyle = NSBezelStyleRounded;
    openLogBtn.controlSize = NSControlSizeSmall;
    openLogBtn.frame = NSMakeRect(innerW - 116, 9, 100, 22);
    [card4 addSubview:openLogBtn];

    NSScrollView* scroll = [[NSScrollView alloc] initWithFrame:NSMakeRect(16, 38, innerW - 32, (H - 436) - 52)];
    scroll.hasVerticalScroller = YES;
    scroll.borderType = NSBezelBorder;

    NSTextView* tv = [[NSTextView alloc] initWithFrame:NSMakeRect(0, 0, innerW - 50, (H - 436) - 52)];
    tv.editable = NO;
    tv.selectable = YES;
    tv.font = [NSFont monospacedSystemFontOfSize:11 weight:NSFontWeightRegular];
    tv.textColor = [NSColor labelColor];
    tv.backgroundColor = [NSColor textBackgroundColor];
    tv.autoresizingMask = NSViewWidthSizable;
    scroll.documentView = tv;
    [card4 addSubview:scroll];
    self.auditTextView = tv;

    item.view = view;
}

- (void)buildSessionsTab:(NSTabViewItem*)item width:(CGFloat)W height:(CGFloat)H {
    WBFlippedView* view = [[WBFlippedView alloc] initWithFrame:NSMakeRect(0, 0, W, H)];
    CGFloat innerW = W - 24;

    NSTextField* tip = [NSTextField labelWithString:@"本地跨账号会话库：不绑定 Google/Cursor 账号，切换账号后可一键复制上下文继续对话"];
    tip.font = [NSFont systemFontOfSize:12];
    tip.textColor = [NSColor secondaryLabelColor];
    tip.frame = NSMakeRect(12, 8, innerW, 18);
    [view addSubview:tip];

    NSSearchField* sf = [[NSSearchField alloc] initWithFrame:NSMakeRect(12, 32, innerW - 310, 26)];
    sf.placeholderString = @"搜索会话标题、标签或内容...";
    sf.target = self;
    sf.action = @selector(onSessionSearch:);
    [view addSubview:sf];
    self.sessionSearchField = sf;

    NSButton* copyCtxBtn = [NSButton buttonWithTitle:@"复制上下文" target:self action:@selector(onCopySessionContext:)];
    copyCtxBtn.bezelStyle = NSBezelStyleRounded;
    copyCtxBtn.frame = NSMakeRect(innerW - 286, 31, 102, 28);
    [view addSubview:copyCtxBtn];

    NSButton* openFolderBtn = [NSButton buttonWithTitle:@"打开目录" target:self action:@selector(onOpenSessionsDir:)];
    openFolderBtn.bezelStyle = NSBezelStyleRounded;
    openFolderBtn.frame = NSMakeRect(innerW - 176, 31, 88, 28);
    [view addSubview:openFolderBtn];

    NSButton* delBtn = [NSButton buttonWithTitle:@"删除" target:self action:@selector(onDeleteSession:)];
    delBtn.bezelStyle = NSBezelStyleRounded;
    if (@available(macOS 11.0, *)) {
        delBtn.hasDestructiveAction = YES;
    }
    delBtn.frame = NSMakeRect(innerW - 80, 31, 72, 28);
    [view addSubview:delBtn];

    NSScrollView* listScroll = [[NSScrollView alloc] initWithFrame:NSMakeRect(12, 68, 240, H - 80)];
    listScroll.hasVerticalScroller = YES;
    listScroll.borderType = NSBezelBorder;

    NSTableView* table = [[NSTableView alloc] initWithFrame:NSMakeRect(0, 0, 240, H - 80)];
    NSTableColumn* col = [[NSTableColumn alloc] initWithIdentifier:@"sessionCol"];
    col.title = @"已归档会话";
    col.width = 220;
    [table addTableColumn:col];
    table.headerView = [[NSTableHeaderView alloc] initWithFrame:NSMakeRect(0, 0, 240, 22)];
    table.dataSource = self;
    table.delegate = self;
    table.rowHeight = 34;
    listScroll.documentView = table;
    [view addSubview:listScroll];
    self.sessionTable = table;

    NSScrollView* prevScroll = [[NSScrollView alloc] initWithFrame:NSMakeRect(264, 68, innerW - 252, H - 80)];
    prevScroll.hasVerticalScroller = YES;
    prevScroll.borderType = NSBezelBorder;

    NSTextView* pv = [[NSTextView alloc] initWithFrame:NSMakeRect(0, 0, innerW - 270, H - 80)];
    pv.editable = NO;
    pv.selectable = YES;
    pv.font = [NSFont monospacedSystemFontOfSize:11.5 weight:NSFontWeightRegular];
    pv.textColor = [NSColor labelColor];
    pv.backgroundColor = [NSColor textBackgroundColor];
    pv.autoresizingMask = NSViewWidthSizable;
    pv.string = @"在左侧选择一条会话即可查看详情。\n\n在 Gemini / Cursor 中只需说：“帮我把这次讨论保存到 Workbench 会话库”，即可跨账号持久保存。";
    prevScroll.documentView = pv;
    [view addSubview:prevScroll];
    self.sessionPreviewView = pv;

    item.view = view;
}

- (void)buildSkillsTab:(NSTabViewItem*)item width:(CGFloat)W height:(CGFloat)H {
    WBFlippedView* view = [[WBFlippedView alloc] initWithFrame:NSMakeRect(0, 0, W, H)];
    CGFloat innerW = W - 24;

    NSTextField* tip = [NSTextField labelWithString:@"统一 Skill 中心：一处管理 SKILL.md，多账号与多客户端共用；在线导入先预览确认再落盘"];
    tip.font = [NSFont systemFontOfSize:12];
    tip.textColor = [NSColor secondaryLabelColor];
    tip.frame = NSMakeRect(12, 8, innerW, 18);
    [view addSubview:tip];

    NSButton* importBtn = [NSButton buttonWithTitle:@"从 GitHub URL 导入..." target:self action:@selector(onImportRemoteSkill:)];
    importBtn.bezelStyle = NSBezelStyleRounded;
    importBtn.frame = NSMakeRect(12, 31, 166, 28);
    [view addSubview:importBtn];

    NSButton* toggleBtn = [NSButton buttonWithTitle:@"启用 / 禁用" target:self action:@selector(onToggleSelectedSkill:)];
    toggleBtn.bezelStyle = NSBezelStyleRounded;
    toggleBtn.frame = NSMakeRect(186, 31, 108, 28);
    [view addSubview:toggleBtn];
    self.skillToggleBtn = toggleBtn;

    NSButton* openFolderBtn = [NSButton buttonWithTitle:@"打开 Skills 目录" target:self action:@selector(onOpenSkillsDir:)];
    openFolderBtn.bezelStyle = NSBezelStyleRounded;
    openFolderBtn.frame = NSMakeRect(innerW - 208, 31, 120, 28);
    [view addSubview:openFolderBtn];

    NSButton* delBtn = [NSButton buttonWithTitle:@"删除" target:self action:@selector(onDeleteSkill:)];
    delBtn.bezelStyle = NSBezelStyleRounded;
    if (@available(macOS 11.0, *)) {
        delBtn.hasDestructiveAction = YES;
    }
    delBtn.frame = NSMakeRect(innerW - 80, 31, 72, 28);
    [view addSubview:delBtn];

    NSScrollView* listScroll = [[NSScrollView alloc] initWithFrame:NSMakeRect(12, 68, 240, H - 80)];
    listScroll.hasVerticalScroller = YES;
    listScroll.borderType = NSBezelBorder;

    NSTableView* table = [[NSTableView alloc] initWithFrame:NSMakeRect(0, 0, 240, H - 80)];
    NSTableColumn* col = [[NSTableColumn alloc] initWithIdentifier:@"skillCol"];
    col.title = @"本地 Skills";
    col.width = 220;
    [table addTableColumn:col];
    table.headerView = [[NSTableHeaderView alloc] initWithFrame:NSMakeRect(0, 0, 240, 22)];
    table.dataSource = self;
    table.delegate = self;
    table.rowHeight = 34;
    listScroll.documentView = table;
    [view addSubview:listScroll];
    self.skillTable = table;

    NSScrollView* prevScroll = [[NSScrollView alloc] initWithFrame:NSMakeRect(264, 68, innerW - 252, H - 80)];
    prevScroll.hasVerticalScroller = YES;
    prevScroll.borderType = NSBezelBorder;

    NSTextView* pv = [[NSTextView alloc] initWithFrame:NSMakeRect(0, 0, innerW - 270, H - 80)];
    pv.editable = NO;
    pv.selectable = YES;
    pv.font = [NSFont monospacedSystemFontOfSize:11.5 weight:NSFontWeightRegular];
    pv.textColor = [NSColor labelColor];
    pv.backgroundColor = [NSColor textBackgroundColor];
    pv.autoresizingMask = NSViewWidthSizable;
    pv.string = @"在左侧选择一个 Skill 即可预览 SKILL.md 内容、来源链接与 SHA-256 校验值。\n\n点击「从 GitHub URL 导入...」可安全拉取公开 SKILL.md 并预览确认后安装。";
    prevScroll.documentView = pv;
    [view addSubview:prevScroll];
    self.skillPreviewView = pv;

    item.view = view;
}

- (void)buildWindowIfNeeded {
    if (self.window) return;

    CGFloat W = 690.0;
    CGFloat H = 720.0;
    NSRect frame = NSMakeRect(0, 0, W, H);
    NSWindowStyleMask style = NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskMiniaturizable;
    NSWindow* win = [[NSWindow alloc] initWithContentRect:frame styleMask:style backing:NSBackingStoreBuffered defer:NO];
    win.title = @"Workbench 控制中心";
    win.releasedWhenClosed = NO;
    win.delegate = self;
    [win center];

    WBFlippedView* root = [[WBFlippedView alloc] initWithFrame:frame];
    win.contentView = root;

    NSTextField* heading = [NSTextField labelWithString:@"Workbench"];
    heading.font = [NSFont systemFontOfSize:22 weight:NSFontWeightBold];
    heading.textColor = [NSColor labelColor];
    heading.frame = NSMakeRect(20, 14, 150, 28);
    [root addSubview:heading];

    self.versionBadge = [NSTextField labelWithString:@"v0.5.0"];
    self.versionBadge.font = [NSFont monospacedSystemFontOfSize:11 weight:NSFontWeightMedium];
    self.versionBadge.textColor = [NSColor secondaryLabelColor];
    self.versionBadge.frame = NSMakeRect(156, 21, 80, 18);
    [root addSubview:self.versionBadge];

    NSTextField* sub = [NSTextField labelWithString:@"独立本地 MCP、跨账号会话库与 Skill 中心"];
    sub.font = [NSFont systemFontOfSize:12 weight:NSFontWeightRegular];
    sub.textColor = [NSColor secondaryLabelColor];
    sub.frame = NSMakeRect(20, 42, 420, 18);
    [root addSubview:sub];

    self.toastLabel = [NSTextField labelWithString:@""];
    self.toastLabel.font = [NSFont systemFontOfSize:12 weight:NSFontWeightMedium];
    self.toastLabel.textColor = [NSColor systemGreenColor];
    self.toastLabel.alignment = NSTextAlignmentRight;
    self.toastLabel.frame = NSMakeRect(370, 20, 210, 18);
    self.toastLabel.hidden = YES;
    [root addSubview:self.toastLabel];

    NSButton* refreshBtn = [NSButton buttonWithTitle:@"刷新状态" target:self action:@selector(onRefreshClick:)];
    refreshBtn.bezelStyle = NSBezelStyleRounded;
    refreshBtn.frame = NSMakeRect(W - 104, 16, 84, 28);
    [root addSubview:refreshBtn];

    CGFloat tabY = 66.0;
    CGFloat tabW = W - 24.0;
    CGFloat tabH = H - tabY - 12.0;
    NSTabView* tv = [[NSTabView alloc] initWithFrame:NSMakeRect(12, tabY, tabW, tabH)];
    tv.delegate = self;

    NSTabViewItem* t1 = [[NSTabViewItem alloc] initWithIdentifier:@"overview"];
    t1.label = @"概览与权限";
    [self buildOverviewTab:t1 width:tabW height:tabH - 36];
    [tv addTabViewItem:t1];

    NSTabViewItem* t2 = [[NSTabViewItem alloc] initWithIdentifier:@"sessions"];
    t2.label = @"会话管理";
    [self buildSessionsTab:t2 width:tabW height:tabH - 36];
    [tv addTabViewItem:t2];

    NSTabViewItem* t3 = [[NSTabViewItem alloc] initWithIdentifier:@"skills"];
    t3.label = @"Skill 中心";
    [self buildSkillsTab:t3 width:tabW height:tabH - 36];
    [tv addTabViewItem:t3];

    [root addSubview:tv];
    self.tabView = tv;
    self.window = win;
}

- (void)showAndActivate {
    [self buildWindowIfNeeded];
    [self refreshState];
    [self reloadSessions];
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

- (void)tabView:(NSTabView*)tabView didSelectTabViewItem:(NSTabViewItem*)tabViewItem {
    if ([tabViewItem.identifier isEqual:@"sessions"]) {
        [self reloadSessions];
    } else if ([tabViewItem.identifier isEqual:@"skills"]) {
        [self reloadSkills];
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

    self.anyAppCheck.state = [st[@"anyApp"] boolValue] ? NSControlStateValueOn : NSControlStateValueOff;
    self.hudCheck.state = [st[@"hudEnabled"] boolValue] ? NSControlStateValueOn : NSControlStateValueOff;

    self.binaryPathLabel.stringValue = [NSString stringWithFormat:@"程序路径：%@", st[@"binaryPath"] ?: @"-"];
    self.configPathLabel.stringValue = [NSString stringWithFormat:@"配置文件：%@", st[@"configPath"] ?: @"-"];

    self.cachedGeminiCmd = st[@"geminiMcpCopy"] ?: @"";
    self.cachedMcpJson = st[@"mcpJsonSnippet"] ?: @"";
    self.cachedRuntimeDir = st[@"runtimeDir"] ?: @"";
    self.cachedSessionsDir = st[@"sessionsDir"] ?: @"";
    self.cachedSkillsDir = st[@"skillsDir"] ?: @"";
    self.cachedLogFile = st[@"logFile"] ?: @"";

    NSArray* lines = st[@"auditLines"];
    if ([lines isKindOfClass:[NSArray class]] && lines.count > 0) {
        self.auditTextView.string = [lines componentsJoinedByString:@"\n"];
    } else {
        self.auditTextView.string = @"暂无审计记录。调用 Workbench 工具后将在此实时显示。";
    }
}

#pragma mark - Sessions Data & Actions

- (void)reloadSessions {
    NSString* q = self.sessionSearchField ? self.sessionSearchField.stringValue : @"";
    char* raw = wb_go_ui_list_sessions_json([q UTF8String]);
    if (!raw) return;
    NSData* data = [NSData dataWithBytes:raw length:strlen(raw)];
    free(raw);
    NSArray* arr = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
    if ([arr isKindOfClass:[NSArray class]]) {
        self.sessionsList = arr;
    } else {
        self.sessionsList = @[];
    }
    [self.sessionTable reloadData];
}

- (void)loadSessionDetail:(NSString*)sessionID {
    if (sessionID.length == 0) return;
    char* raw = wb_go_ui_read_session_json([sessionID UTF8String]);
    if (!raw) return;
    NSData* data = [NSData dataWithBytes:raw length:strlen(raw)];
    free(raw);
    NSDictionary* rec = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
    if (![rec isKindOfClass:[NSDictionary class]] || !rec[@"id"]) return;

    self.selectedSessionID = rec[@"id"];
    NSString* title = rec[@"title"] ?: @"-";
    NSString* source = rec[@"source"] ?: @"local";
    NSString* updated = rec[@"updatedAt"] ?: @"";
    NSArray* tags = rec[@"tags"];
    NSString* tagStr = ([tags isKindOfClass:[NSArray class]] && tags.count > 0) ? [tags componentsJoinedByString:@", "] : @"无";
    NSString* content = rec[@"content"] ?: @"";

    NSString* md = [NSString stringWithFormat:@"# %@\n- ID: %@\n- 来源: %@\n- 标签: %@\n- 更新时间: %@\n\n%@",
                    title, rec[@"id"], source, tagStr, updated, content];
    self.selectedSessionMarkdown = md;
    self.sessionPreviewView.string = md;
}

- (void)onSessionSearch:(id)sender {
    [self reloadSessions];
}

- (void)onCopySessionContext:(id)sender {
    if (self.selectedSessionMarkdown.length == 0) {
        [self showToast:@"请先选择一条会话"];
        return;
    }
    [self copyText:self.selectedSessionMarkdown toast:@"已复制会话上下文，可在新账号直接粘贴"];
}

- (void)onOpenSessionsDir:(id)sender {
    if (self.cachedSessionsDir.length > 0) {
        [[NSFileManager defaultManager] createDirectoryAtPath:self.cachedSessionsDir withIntermediateDirectories:YES attributes:nil error:nil];
        [[NSWorkspace sharedWorkspace] openURL:[NSURL fileURLWithPath:self.cachedSessionsDir]];
    }
}

- (void)onDeleteSession:(id)sender {
    if (self.selectedSessionID.length == 0) {
        [self showToast:@"请先选择要删除的会话"];
        return;
    }
    if (wb_go_ui_delete_session([self.selectedSessionID UTF8String])) {
        self.selectedSessionID = nil;
        self.selectedSessionMarkdown = nil;
        self.sessionPreviewView.string = @"会话已删除。";
        [self reloadSessions];
        [self showToast:@"已删除选中会话"];
    }
}

#pragma mark - Skills Data & Actions

- (void)reloadSkills {
    char* raw = wb_go_ui_list_skills_json();
    if (!raw) return;
    NSData* data = [NSData dataWithBytes:raw length:strlen(raw)];
    free(raw);
    NSArray* arr = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
    if ([arr isKindOfClass:[NSArray class]]) {
        self.skillsList = arr;
    } else {
        self.skillsList = @[];
    }
    [self.skillTable reloadData];
}

- (void)loadSkillDetail:(NSString*)skillName {
    if (skillName.length == 0) return;
    char* raw = wb_go_ui_read_skill_json([skillName UTF8String]);
    if (!raw) return;
    NSData* data = [NSData dataWithBytes:raw length:strlen(raw)];
    free(raw);
    NSDictionary* info = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
    if (![info isKindOfClass:[NSDictionary class]] || !info[@"name"]) return;

    self.selectedSkillName = info[@"name"];
    self.selectedSkillEnabled = [info[@"enabled"] boolValue];
    self.skillToggleBtn.title = self.selectedSkillEnabled ? @"禁用 Skill" : @"启用 Skill";

    NSString* src = info[@"sourceUrl"] ?: @"本地创建";
    if ([src length] == 0) src = @"本地创建";
    NSString* sha = info[@"sha256"] ?: @"-";
    NSString* content = info[@"content"] ?: @"";

    self.skillPreviewView.string = [NSString stringWithFormat:@"名称: %@  [%@]\n来源: %@\nSHA-256: %@\n----------------------------------------\n%@",
                                    info[@"name"],
                                    self.selectedSkillEnabled ? @"已启用" : @"已禁用",
                                    src,
                                    sha,
                                    content];
}

- (void)onToggleSelectedSkill:(id)sender {
    if (self.selectedSkillName.length == 0) {
        [self showToast:@"请先选择一个 Skill"];
        return;
    }
    BOOL next = !self.selectedSkillEnabled;
    if (wb_go_ui_toggle_skill([self.selectedSkillName UTF8String], next)) {
        [self reloadSkills];
        [self loadSkillDetail:self.selectedSkillName];
        [self showToast:(next ? @"已启用 Skill" : @"已禁用 Skill")];
    }
}

- (void)onOpenSkillsDir:(id)sender {
    if (self.cachedSkillsDir.length > 0) {
        [[NSFileManager defaultManager] createDirectoryAtPath:self.cachedSkillsDir withIntermediateDirectories:YES attributes:nil error:nil];
        [[NSWorkspace sharedWorkspace] openURL:[NSURL fileURLWithPath:self.cachedSkillsDir]];
    }
}

- (void)onDeleteSkill:(id)sender {
    if (self.selectedSkillName.length == 0) {
        [self showToast:@"请先选择要删除的 Skill"];
        return;
    }
    if (wb_go_ui_delete_skill([self.selectedSkillName UTF8String])) {
        self.selectedSkillName = nil;
        self.skillPreviewView.string = @"Skill 已删除。";
        [self reloadSkills];
        [self showToast:@"已删除选中 Skill"];
    }
}

- (void)onImportRemoteSkill:(id)sender {
    NSAlert* prompt = [[NSAlert alloc] init];
    prompt.messageText = @"从 GitHub URL 导入 Skill";
    prompt.informativeText = @"仅支持公开 GitHub / Gist 的 SKILL.md 链接；导入前会先拉取源码预览并核对哈希。";
    [prompt addButtonWithTitle:@"拉取并预览"];
    [prompt addButtonWithTitle:@"取消"];

    NSTextField* input = [[NSTextField alloc] initWithFrame:NSMakeRect(0, 0, 420, 24)];
    input.placeholderString = @"粘贴 GitHub SKILL.md 文件链接";
    prompt.accessoryView = input;

    if ([prompt runModal] != NSAlertFirstButtonReturn) return;
    NSString* urlStr = [input.stringValue stringByTrimmingCharactersInSet:[NSCharacterSet whitespaceAndNewlineCharacterSet]];
    if (urlStr.length == 0) return;

    char* rawPrev = wb_go_ui_preview_remote_skill_json([urlStr UTF8String]);
    if (!rawPrev) return;
    NSData* data = [NSData dataWithBytes:rawPrev length:strlen(rawPrev)];
    free(rawPrev);
    NSDictionary* prev = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
    if (![prev isKindOfClass:[NSDictionary class]] || ![prev[@"ok"] boolValue]) {
        NSAlert* errAlert = [[NSAlert alloc] init];
        errAlert.messageText = @"无法加载远端 Skill";
        errAlert.informativeText = prev[@"error"] ?: @"未知错误";
        [errAlert runModal];
        return;
    }

    NSString* skillName = prev[@"name"] ?: @"";
    NSString* resolvedURL = prev[@"resolvedUrl"] ?: urlStr;
    NSString* sha256 = prev[@"sha256"] ?: @"";
    NSString* content = prev[@"content"] ?: @"";

    NSAlert* confirm = [[NSAlert alloc] init];
    confirm.messageText = [NSString stringWithFormat:@"确认导入 Skill：%@", skillName.length > 0 ? skillName : @"(未命名)"];
    confirm.informativeText = [NSString stringWithFormat:@"来源: %@\nSHA-256: %@\n请核对下方 SKILL.md 内容，确认无误后再保存到本机。", resolvedURL, sha256];
    [confirm addButtonWithTitle:@"确认导入"];
    [confirm addButtonWithTitle:@"取消"];

    NSScrollView* scroll = [[NSScrollView alloc] initWithFrame:NSMakeRect(0, 0, 460, 220)];
    scroll.hasVerticalScroller = YES;
    scroll.borderType = NSBezelBorder;
    NSTextView* tv = [[NSTextView alloc] initWithFrame:NSMakeRect(0, 0, 444, 220)];
    tv.editable = NO;
    tv.font = [NSFont monospacedSystemFontOfSize:11 weight:NSFontWeightRegular];
    tv.string = content;
    scroll.documentView = tv;
    confirm.accessoryView = scroll;

    if ([confirm runModal] != NSAlertFirstButtonReturn) return;

    char* rawInst = wb_go_ui_install_skill_json([skillName UTF8String], [resolvedURL UTF8String], [content UTF8String]);
    if (!rawInst) return;
    NSData* instData = [NSData dataWithBytes:rawInst length:strlen(rawInst)];
    free(rawInst);
    NSDictionary* instRes = [NSJSONSerialization JSONObjectWithData:instData options:0 error:nil];
    if ([instRes isKindOfClass:[NSDictionary class]] && [instRes[@"ok"] boolValue]) {
        [self reloadSkills];
        if (skillName.length > 0) {
            [self loadSkillDetail:skillName];
        }
        [self showToast:@"Skill 导入成功"];
    } else {
        [self showToast:(instRes[@"error"] ?: @"Skill 导入失败")];
    }
}

#pragma mark - NSTableViewDataSource / Delegate

- (NSInteger)numberOfRowsInTableView:(NSTableView*)tableView {
    if (tableView == self.sessionTable) {
        return (NSInteger)self.sessionsList.count;
    }
    if (tableView == self.skillTable) {
        return (NSInteger)self.skillsList.count;
    }
    return 0;
}

- (NSView*)tableView:(NSTableView*)tableView viewForTableColumn:(NSTableColumn*)tableColumn row:(NSInteger)row {
    NSString* ident = tableColumn.identifier;
    NSTableCellView* cell = [tableView makeViewWithIdentifier:ident owner:self];
    if (!cell) {
        cell = [[NSTableCellView alloc] initWithFrame:NSMakeRect(0, 0, tableColumn.width, 34)];
        cell.identifier = ident;
        NSTextField* tf = [NSTextField labelWithString:@""];
        tf.lineBreakMode = NSLineBreakByTruncatingTail;
        tf.font = [NSFont systemFontOfSize:12];
        tf.frame = NSMakeRect(6, 7, tableColumn.width - 12, 20);
        tf.autoresizingMask = NSViewWidthSizable;
        [cell addSubview:tf];
        cell.textField = tf;
    }
    if (tableView == self.sessionTable && row >= 0 && (NSUInteger)row < self.sessionsList.count) {
        NSDictionary* item = self.sessionsList[(NSUInteger)row];
        NSString* title = item[@"title"] ?: item[@"id"] ?: @"";
        NSString* src = item[@"source"] ?: @"";
        cell.textField.stringValue = src.length > 0 ? [NSString stringWithFormat:@"[%@] %@", src, title] : title;
    } else if (tableView == self.skillTable && row >= 0 && (NSUInteger)row < self.skillsList.count) {
        NSDictionary* item = self.skillsList[(NSUInteger)row];
        BOOL en = [item[@"enabled"] boolValue];
        NSString* name = item[@"name"] ?: @"";
        cell.textField.stringValue = [NSString stringWithFormat:@"%@ %@", en ? @"●" : @"○", name];
    }
    return cell;
}

- (void)tableViewSelectionDidChange:(NSNotification*)notification {
    NSTableView* tv = notification.object;
    NSInteger row = tv.selectedRow;
    if (tv == self.sessionTable && row >= 0 && (NSUInteger)row < self.sessionsList.count) {
        NSDictionary* item = self.sessionsList[(NSUInteger)row];
        [self loadSessionDetail:item[@"id"]];
    } else if (tv == self.skillTable && row >= 0 && (NSUInteger)row < self.skillsList.count) {
        NSDictionary* item = self.skillsList[(NSUInteger)row];
        [self loadSkillDetail:item[@"name"]];
    }
}

#pragma mark - Overview Actions

- (void)onRefreshClick:(id)sender {
    [self refreshState];
    [self reloadSessions];
    [self reloadSkills];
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
