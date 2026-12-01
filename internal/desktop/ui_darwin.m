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

@interface WBControlCenterController : NSObject <NSWindowDelegate, NSTableViewDataSource, NSTableViewDelegate>
@property (strong) NSWindow* window;
@property (strong) NSTimer* refreshTimer;

// Sidebar
@property (strong) NSButton* navProjectsBtn;
@property (strong) NSButton* navSkillsBtn;
@property (strong) NSButton* navStatusBtn;
@property (strong) NSTextField* versionBadge;
@property (strong) NSTextField* toastLabel;

// Pages
@property (strong) NSView* pageProjects;
@property (strong) NSView* pageSkills;
@property (strong) NSView* pageStatus;
@property (assign) NSInteger activePageIndex;

// Page 1: Project Launcher
@property (strong) NSTableView* projectTable;
@property (strong) NSArray<NSDictionary*>* projectsList;
@property (copy) NSString* selectedProjectID;
@property (strong) NSTextField* projNameField;
@property (strong) NSTextField* projFolderField;
@property (strong) NSPopUpButton* projSkillPopup;
@property (strong) NSTextView* projPromptView;
@property (strong) NSButton* projAutoPasteCheck;

// Page 2: Skill Hub
@property (strong) NSTableView* skillTable;
@property (strong) NSArray<NSDictionary*>* skillsList;
@property (copy) NSString* selectedSkillName;
@property (strong) NSTextField* skillTitleLabel;
@property (strong) NSTextField* skillMetaLabel;
@property (strong) NSTextView* skillPreviewView;

// Page 3: Status & Safety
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

// Cached paths
@property (copy) NSString* cachedGeminiCmd;
@property (copy) NSString* cachedMcpJson;
@property (copy) NSString* cachedRuntimeDir;
@property (copy) NSString* cachedSkillsDir;
@property (copy) NSString* cachedLogFile;

- (void)showAndActivate;
- (void)refreshState;
@end

@implementation WBControlCenterController

- (NSView*)makeCardAtRect:(NSRect)rect {
    WBFlippedView* card = [[WBFlippedView alloc] initWithFrame:rect];
    card.wantsLayer = YES;
    card.layer.cornerRadius = 10.0;
    card.layer.borderWidth = 1.0;
    card.layer.borderColor = [[NSColor separatorColor] CGColor];
    card.layer.backgroundColor = [[NSColor controlBackgroundColor] CGColor];
    return card;
}

- (NSView*)makeDotAtX:(CGFloat)x y:(CGFloat)y {
    NSView* dot = [[NSView alloc] initWithFrame:NSMakeRect(x, y, 8, 8)];
    dot.wantsLayer = YES;
    dot.layer.cornerRadius = 4.0;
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
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(2600 * NSEC_PER_MSEC)), dispatch_get_main_queue(), ^{
        if ([weakSelf.toastLabel.stringValue isEqualToString:msg]) {
            weakSelf.toastLabel.stringValue = @"";
            weakSelf.toastLabel.hidden = YES;
        }
    });
}

- (NSButton*)makeSidebarButtonAtY:(CGFloat)y title:(NSString*)title symbol:(NSString*)symbol tag:(NSInteger)tag {
    NSButton* btn = [[NSButton alloc] initWithFrame:NSMakeRect(12, y, 172, 34)];
    btn.title = title;
    btn.tag = tag;
    btn.target = self;
    btn.action = @selector(onSelectNav:);
    btn.bordered = NO;
    btn.wantsLayer = YES;
    btn.layer.cornerRadius = 7.0;
    btn.font = [NSFont systemFontOfSize:13 weight:NSFontWeightMedium];
    btn.imagePosition = NSImageLeading;
    btn.alignment = NSTextAlignmentLeft;
    if (@available(macOS 11.0, *)) {
        NSImage* img = [NSImage imageWithSystemSymbolName:symbol accessibilityDescription:title];
        if (img) {
            img.template = YES;
            btn.image = img;
        }
    }
    return btn;
}

- (void)selectPage:(NSInteger)idx {
    self.activePageIndex = idx;
    self.pageProjects.hidden = (idx != 0);
    self.pageSkills.hidden = (idx != 1);
    self.pageStatus.hidden = (idx != 2);

    NSArray<NSButton*>* btns = @[self.navProjectsBtn, self.navSkillsBtn, self.navStatusBtn];
    for (NSButton* b in btns) {
        BOOL active = (b.tag == idx);
        b.layer.backgroundColor = active
            ? [[NSColor controlAccentColor] colorWithAlphaComponent:0.16].CGColor
            : [NSColor clearColor].CGColor;
        b.contentTintColor = active ? [NSColor controlAccentColor] : [NSColor labelColor];
    }
    if (idx == 0) {
        [self reloadProjects];
    } else if (idx == 1) {
        [self reloadSkills];
    } else {
        [self refreshState];
    }
}

- (void)onSelectNav:(NSButton*)sender {
    [self selectPage:sender.tag];
}

#pragma mark - Page 1: Project Launcher

- (void)buildProjectsPageWithWidth:(CGFloat)W height:(CGFloat)H {
    WBFlippedView* page = [[WBFlippedView alloc] initWithFrame:NSMakeRect(0, 0, W, H)];

    NSTextField* title = [NSTextField labelWithString:@"快捷启动"];
    title.font = [NSFont systemFontOfSize:20 weight:NSFontWeightBold];
    title.frame = NSMakeRect(24, 22, 160, 26);
    [page addSubview:title];

    NSTextField* sub = [NSTextField labelWithString:@"携带工作目录、关联技能与启动任务，一键唤起 Gemini"];
    sub.font = [NSFont systemFontOfSize:12];
    sub.textColor = [NSColor secondaryLabelColor];
    sub.frame = NSMakeRect(24, 50, 380, 16);
    [page addSubview:sub];

    NSButton* addBtn = [NSButton buttonWithTitle:@"+ 新建项目" target:self action:@selector(onNewProject:)];
    addBtn.bezelStyle = NSBezelStyleRounded;
    addBtn.frame = NSMakeRect(W - 122, 22, 98, 28);
    [page addSubview:addBtn];

    // Left list card
    NSView* listCard = [self makeCardAtRect:NSMakeRect(24, 78, 198, H - 100)];
    [page addSubview:listCard];

    NSScrollView* listScroll = [[NSScrollView alloc] initWithFrame:NSMakeRect(4, 6, 190, (H - 100) - 12)];
    listScroll.hasVerticalScroller = YES;
    listScroll.drawsBackground = NO;
    listScroll.borderType = NSNoBorder;

    NSTableView* table = [[NSTableView alloc] initWithFrame:listScroll.bounds];
    NSTableColumn* col = [[NSTableColumn alloc] initWithIdentifier:@"projCol"];
    col.width = 176;
    [table addTableColumn:col];
    table.headerView = nil;
    table.backgroundColor = [NSColor clearColor];
    table.dataSource = self;
    table.delegate = self;
    table.rowHeight = 46;
    listScroll.documentView = table;
    [listCard addSubview:listScroll];
    self.projectTable = table;

    // Right editor card
    CGFloat rx = 236.0;
    CGFloat rw = W - rx - 24.0;
    CGFloat rh = H - 100.0;
    NSView* card = [self makeCardAtRect:NSMakeRect(rx, 78, rw, rh)];
    [page addSubview:card];

    NSTextField* l1 = [NSTextField labelWithString:@"项目名称"];
    l1.font = [NSFont systemFontOfSize:11.5 weight:NSFontWeightMedium];
    l1.textColor = [NSColor secondaryLabelColor];
    l1.frame = NSMakeRect(16, 16, 100, 16);
    [card addSubview:l1];

    self.projNameField = [[NSTextField alloc] initWithFrame:NSMakeRect(16, 36, rw - 32, 26)];
    self.projNameField.placeholderString = @"例如：workbench";
    [card addSubview:self.projNameField];

    NSTextField* l2 = [NSTextField labelWithString:@"工作目录（无需每次在 Gemini 中重新挂载）"];
    l2.font = [NSFont systemFontOfSize:11.5 weight:NSFontWeightMedium];
    l2.textColor = [NSColor secondaryLabelColor];
    l2.frame = NSMakeRect(16, 72, rw - 32, 16);
    [card addSubview:l2];

    self.projFolderField = [[NSTextField alloc] initWithFrame:NSMakeRect(16, 92, rw - 110, 26)];
    self.projFolderField.placeholderString = @"/Users/...";
    [card addSubview:self.projFolderField];

    NSButton* pickDirBtn = [NSButton buttonWithTitle:@"选择..." target:self action:@selector(onPickProjectFolder:)];
    pickDirBtn.bezelStyle = NSBezelStyleRounded;
    pickDirBtn.frame = NSMakeRect(rw - 86, 91, 70, 28);
    [card addSubview:pickDirBtn];

    NSTextField* l3 = [NSTextField labelWithString:@"关联插件技能（零污染注入，按需读取）"];
    l3.font = [NSFont systemFontOfSize:11.5 weight:NSFontWeightMedium];
    l3.textColor = [NSColor secondaryLabelColor];
    l3.frame = NSMakeRect(16, 128, rw - 32, 16);
    [card addSubview:l3];

    self.projSkillPopup = [[NSPopUpButton alloc] initWithFrame:NSMakeRect(16, 148, rw - 32, 26) pullsDown:NO];
    [card addSubview:self.projSkillPopup];

    NSTextField* l4 = [NSTextField labelWithString:@"启动任务模板"];
    l4.font = [NSFont systemFontOfSize:11.5 weight:NSFontWeightMedium];
    l4.textColor = [NSColor secondaryLabelColor];
    l4.frame = NSMakeRect(16, 184, 200, 16);
    [card addSubview:l4];

    NSScrollView* pScroll = [[NSScrollView alloc] initWithFrame:NSMakeRect(16, 204, rw - 32, rh - 306)];
    pScroll.hasVerticalScroller = YES;
    pScroll.borderType = NSBezelBorder;

    NSTextView* ptv = [[NSTextView alloc] initWithFrame:NSMakeRect(0, 0, rw - 48, rh - 306)];
    ptv.font = [NSFont systemFontOfSize:12.5];
    ptv.textColor = [NSColor labelColor];
    ptv.backgroundColor = [NSColor textBackgroundColor];
    ptv.textContainerInset = NSMakeSize(8, 8);
    ptv.autoresizingMask = NSViewWidthSizable;
    pScroll.documentView = ptv;
    [card addSubview:pScroll];
    self.projPromptView = ptv;

    self.projAutoPasteCheck = [NSButton checkboxWithTitle:@"启动时自动新建对话并粘贴（Cmd+N + Cmd+V，不自动发送）" target:nil action:nil];
    self.projAutoPasteCheck.font = [NSFont systemFontOfSize:11.5];
    self.projAutoPasteCheck.frame = NSMakeRect(16, rh - 90, rw - 32, 20);
    [card addSubview:self.projAutoPasteCheck];

    NSButton* launchBtn = [NSButton buttonWithTitle:@"在 Gemini 中启动" target:self action:@selector(onLaunchProject:)];
    launchBtn.bezelStyle = NSBezelStyleRounded;
    if (@available(macOS 11.0, *)) {
        launchBtn.bezelColor = [NSColor controlAccentColor];
    }
    launchBtn.keyEquivalent = @"\r";
    launchBtn.frame = NSMakeRect(16, rh - 52, 152, 32);
    [card addSubview:launchBtn];

    NSButton* saveBtn = [NSButton buttonWithTitle:@"保存" target:self action:@selector(onSaveProject:)];
    saveBtn.bezelStyle = NSBezelStyleRounded;
    saveBtn.frame = NSMakeRect(rw - 156, rh - 50, 66, 28);
    [card addSubview:saveBtn];

    NSButton* delBtn = [NSButton buttonWithTitle:@"删除" target:self action:@selector(onDeleteProject:)];
    delBtn.bezelStyle = NSBezelStyleRounded;
    if (@available(macOS 11.0, *)) {
        delBtn.hasDestructiveAction = YES;
    }
    delBtn.frame = NSMakeRect(rw - 82, rh - 50, 66, 28);
    [card addSubview:delBtn];

    self.pageProjects = page;
}

#pragma mark - Page 2: Skill Hub

- (void)buildSkillsPageWithWidth:(CGFloat)W height:(CGFloat)H {
    WBFlippedView* page = [[WBFlippedView alloc] initWithFrame:NSMakeRect(0, 0, W, H)];

    NSTextField* title = [NSTextField labelWithString:@"Skill 中心"];
    title.font = [NSFont systemFontOfSize:20 weight:NSFontWeightBold];
    title.frame = NSMakeRect(24, 22, 140, 26);
    [page addSubview:title];

    NSTextField* sub = [NSTextField labelWithString:@"插件级零污染技能集合：不写入 Gemini 列表，连上自动注入、断开即消失"];
    sub.font = [NSFont systemFontOfSize:12];
    sub.textColor = [NSColor secondaryLabelColor];
    sub.frame = NSMakeRect(24, 50, 440, 16);
    [page addSubview:sub];

    NSButton* localBtn = [NSButton buttonWithTitle:@"导入本地..." target:self action:@selector(onImportLocalSkill:)];
    localBtn.bezelStyle = NSBezelStyleRounded;
    localBtn.frame = NSMakeRect(W - 294, 22, 92, 28);
    [page addSubview:localBtn];

    NSButton* ghBtn = [NSButton buttonWithTitle:@"GitHub 导入..." target:self action:@selector(onImportRemoteSkill:)];
    ghBtn.bezelStyle = NSBezelStyleRounded;
    ghBtn.frame = NSMakeRect(W - 194, 22, 108, 28);
    [page addSubview:ghBtn];

    NSButton* dirBtn = [NSButton buttonWithTitle:@"目录" target:self action:@selector(onOpenSkillsDir:)];
    dirBtn.bezelStyle = NSBezelStyleRounded;
    dirBtn.frame = NSMakeRect(W - 78, 22, 54, 28);
    [page addSubview:dirBtn];

    // Left list card
    NSView* listCard = [self makeCardAtRect:NSMakeRect(24, 78, 214, H - 100)];
    [page addSubview:listCard];

    NSScrollView* listScroll = [[NSScrollView alloc] initWithFrame:NSMakeRect(4, 6, 206, (H - 100) - 12)];
    listScroll.hasVerticalScroller = YES;
    listScroll.drawsBackground = NO;
    listScroll.borderType = NSNoBorder;

    NSTableView* table = [[NSTableView alloc] initWithFrame:listScroll.bounds];
    NSTableColumn* col = [[NSTableColumn alloc] initWithIdentifier:@"skillCol"];
    col.width = 192;
    [table addTableColumn:col];
    table.headerView = nil;
    table.backgroundColor = [NSColor clearColor];
    table.dataSource = self;
    table.delegate = self;
    table.rowHeight = 52;
    listScroll.documentView = table;
    [listCard addSubview:listScroll];
    self.skillTable = table;

    // Right preview card
    CGFloat rx = 252.0;
    CGFloat rw = W - rx - 24.0;
    CGFloat rh = H - 100.0;
    NSView* card = [self makeCardAtRect:NSMakeRect(rx, 78, rw, rh)];
    [page addSubview:card];

    self.skillTitleLabel = [NSTextField labelWithString:@"选择一个 Skill"];
    self.skillTitleLabel.font = [NSFont systemFontOfSize:15 weight:NSFontWeightSemibold];
    self.skillTitleLabel.frame = NSMakeRect(16, 14, rw - 98, 20);
    [card addSubview:self.skillTitleLabel];

    self.skillMetaLabel = [NSTextField labelWithString:@"右侧开关可控制是否自动注入到 MCP"];
    self.skillMetaLabel.font = [NSFont systemFontOfSize:11];
    self.skillMetaLabel.textColor = [NSColor secondaryLabelColor];
    self.skillMetaLabel.lineBreakMode = NSLineBreakByTruncatingMiddle;
    self.skillMetaLabel.frame = NSMakeRect(16, 36, rw - 98, 16);
    [card addSubview:self.skillMetaLabel];

    NSButton* delBtn = [NSButton buttonWithTitle:@"删除" target:self action:@selector(onDeleteSkill:)];
    delBtn.bezelStyle = NSBezelStyleRounded;
    if (@available(macOS 11.0, *)) {
        delBtn.hasDestructiveAction = YES;
    }
    delBtn.frame = NSMakeRect(rw - 76, 18, 60, 26);
    [card addSubview:delBtn];

    NSScrollView* prevScroll = [[NSScrollView alloc] initWithFrame:NSMakeRect(16, 62, rw - 32, rh - 78)];
    prevScroll.hasVerticalScroller = YES;
    prevScroll.borderType = NSBezelBorder;

    NSTextView* pv = [[NSTextView alloc] initWithFrame:NSMakeRect(0, 0, rw - 48, rh - 78)];
    pv.editable = NO;
    pv.selectable = YES;
    pv.font = [NSFont monospacedSystemFontOfSize:11.5 weight:NSFontWeightRegular];
    pv.textColor = [NSColor labelColor];
    pv.backgroundColor = [NSColor textBackgroundColor];
    pv.textContainerInset = NSMakeSize(12, 12);
    pv.autoresizingMask = NSViewWidthSizable;
    prevScroll.documentView = pv;
    [card addSubview:prevScroll];
    self.skillPreviewView = pv;

    page.hidden = YES;
    self.pageSkills = page;
}

#pragma mark - Page 3: Status & Safety

- (void)buildStatusPageWithWidth:(CGFloat)W height:(CGFloat)H {
    WBFlippedView* page = [[WBFlippedView alloc] initWithFrame:NSMakeRect(0, 0, W, H)];
    CGFloat innerW = W - 48;

    NSTextField* title = [NSTextField labelWithString:@"状态与安全"];
    title.font = [NSFont systemFontOfSize:20 weight:NSFontWeightBold];
    title.frame = NSMakeRect(24, 22, 160, 26);
    [page addSubview:title];

    NSButton* refreshBtn = [NSButton buttonWithTitle:@"刷新状态" target:self action:@selector(onRefreshClick:)];
    refreshBtn.bezelStyle = NSBezelStyleRounded;
    refreshBtn.frame = NSMakeRect(W - 108, 22, 84, 28);
    [page addSubview:refreshBtn];

    // Card 1: Permissions
    NSView* card1 = [self makeCardAtRect:NSMakeRect(24, 62, innerW, 134)];
    [page addSubview:card1];

    self.transportDot = [self makeDotAtX:16 y:20];
    self.transportLabel = [NSTextField labelWithString:@"本地通信通道：检测中..."];
    self.transportLabel.font = [NSFont systemFontOfSize:12.5];
    self.transportLabel.frame = NSMakeRect(34, 15, innerW - 50, 18);
    [card1 addSubview:self.transportDot];
    [card1 addSubview:self.transportLabel];

    self.axDot = [self makeDotAtX:16 y:48];
    self.axLabel = [NSTextField labelWithString:@"辅助功能权限：检测中..."];
    self.axLabel.font = [NSFont systemFontOfSize:12.5];
    self.axLabel.frame = NSMakeRect(34, 43, innerW - 130, 18);
    NSButton* axBtn = [NSButton buttonWithTitle:@"前往设置" target:self action:@selector(onOpenAXSettings:)];
    axBtn.bezelStyle = NSBezelStyleRounded;
    axBtn.controlSize = NSControlSizeSmall;
    axBtn.frame = NSMakeRect(innerW - 92, 41, 76, 22);
    [card1 addSubview:self.axDot];
    [card1 addSubview:self.axLabel];
    [card1 addSubview:axBtn];

    self.screenDot = [self makeDotAtX:16 y:76];
    self.screenLabel = [NSTextField labelWithString:@"屏幕录制权限：检测中..."];
    self.screenLabel.font = [NSFont systemFontOfSize:12.5];
    self.screenLabel.frame = NSMakeRect(34, 71, innerW - 130, 18);
    NSButton* scrBtn = [NSButton buttonWithTitle:@"前往设置" target:self action:@selector(onOpenScreenSettings:)];
    scrBtn.bezelStyle = NSBezelStyleRounded;
    scrBtn.controlSize = NSControlSizeSmall;
    scrBtn.frame = NSMakeRect(innerW - 92, 69, 76, 22);
    [card1 addSubview:self.screenDot];
    [card1 addSubview:self.screenLabel];
    [card1 addSubview:scrBtn];

    self.cdpDot = [self makeDotAtX:16 y:104];
    self.cdpLabel = [NSTextField labelWithString:@"Chrome 调试端口 (9222)：检测中..."];
    self.cdpLabel.font = [NSFont systemFontOfSize:12.5];
    self.cdpLabel.frame = NSMakeRect(34, 99, innerW - 50, 18);
    [card1 addSubview:self.cdpDot];
    [card1 addSubview:self.cdpLabel];

    // Card 2: Toggles & MCP
    NSView* card2 = [self makeCardAtRect:NSMakeRect(24, 208, innerW, 134)];
    [page addSubview:card2];

    self.anyAppCheck = [NSButton checkboxWithTitle:@"允许控制本机任意应用 (permissions.anyApp)" target:self action:@selector(onToggleAnyApp:)];
    self.anyAppCheck.font = [NSFont systemFontOfSize:12.5];
    self.anyAppCheck.frame = NSMakeRect(16, 14, innerW - 32, 20);
    [card2 addSubview:self.anyAppCheck];

    self.hudCheck = [NSButton checkboxWithTitle:@"AI 操控时显示顶部悬浮状态条与点击高亮" target:self action:@selector(onToggleHUD:)];
    self.hudCheck.font = [NSFont systemFontOfSize:12.5];
    self.hudCheck.frame = NSMakeRect(16, 40, innerW - 32, 20);
    [card2 addSubview:self.hudCheck];

    self.binaryPathLabel = [NSTextField labelWithString:@"程序：-"];
    self.binaryPathLabel.font = [NSFont monospacedSystemFontOfSize:10.5 weight:NSFontWeightRegular];
    self.binaryPathLabel.textColor = [NSColor secondaryLabelColor];
    self.binaryPathLabel.lineBreakMode = NSLineBreakByTruncatingMiddle;
    self.binaryPathLabel.frame = NSMakeRect(16, 68, innerW - 32, 14);
    [card2 addSubview:self.binaryPathLabel];

    self.configPathLabel = [NSTextField labelWithString:@"配置：-"];
    self.configPathLabel.font = [NSFont monospacedSystemFontOfSize:10.5 weight:NSFontWeightRegular];
    self.configPathLabel.textColor = [NSColor secondaryLabelColor];
    self.configPathLabel.lineBreakMode = NSLineBreakByTruncatingMiddle;
    self.configPathLabel.frame = NSMakeRect(16, 84, innerW - 32, 14);
    [card2 addSubview:self.configPathLabel];

    NSButton* copyGeminiBtn = [NSButton buttonWithTitle:@"复制 Gemini 参数" target:self action:@selector(onCopyGeminiConfig:)];
    copyGeminiBtn.bezelStyle = NSBezelStyleRounded;
    copyGeminiBtn.controlSize = NSControlSizeSmall;
    copyGeminiBtn.frame = NSMakeRect(16, 102, 136, 24);
    [card2 addSubview:copyGeminiBtn];

    NSButton* copyJsonBtn = [NSButton buttonWithTitle:@"复制 MCP JSON" target:self action:@selector(onCopyMcpJson:)];
    copyJsonBtn.bezelStyle = NSBezelStyleRounded;
    copyJsonBtn.controlSize = NSControlSizeSmall;
    copyJsonBtn.frame = NSMakeRect(160, 102, 126, 24);
    [card2 addSubview:copyJsonBtn];

    NSButton* openDirBtn = [NSButton buttonWithTitle:@"打开数据目录" target:self action:@selector(onOpenRuntimeDir:)];
    openDirBtn.bezelStyle = NSBezelStyleRounded;
    openDirBtn.controlSize = NSControlSizeSmall;
    openDirBtn.frame = NSMakeRect(294, 102, 108, 24);
    [card2 addSubview:openDirBtn];

    // Card 3: Audit
    NSView* card3 = [self makeCardAtRect:NSMakeRect(24, 354, innerW, H - 376)];
    [page addSubview:card3];

    NSTextField* aTitle = [NSTextField labelWithString:@"实时操作审计（最近 20 条）"];
    aTitle.font = [NSFont systemFontOfSize:12.5 weight:NSFontWeightSemibold];
    aTitle.frame = NSMakeRect(16, 12, 240, 18);
    [card3 addSubview:aTitle];

    NSButton* openLogBtn = [NSButton buttonWithTitle:@"打开完整日志" target:self action:@selector(onOpenLogFile:)];
    openLogBtn.bezelStyle = NSBezelStyleRounded;
    openLogBtn.controlSize = NSControlSizeSmall;
    openLogBtn.frame = NSMakeRect(innerW - 112, 9, 96, 22);
    [card3 addSubview:openLogBtn];

    NSScrollView* scroll = [[NSScrollView alloc] initWithFrame:NSMakeRect(16, 38, innerW - 32, (H - 376) - 52)];
    scroll.hasVerticalScroller = YES;
    scroll.borderType = NSBezelBorder;

    NSTextView* tv = [[NSTextView alloc] initWithFrame:NSMakeRect(0, 0, innerW - 48, (H - 376) - 52)];
    tv.editable = NO;
    tv.selectable = YES;
    tv.font = [NSFont monospacedSystemFontOfSize:11 weight:NSFontWeightRegular];
    tv.textColor = [NSColor labelColor];
    tv.backgroundColor = [NSColor textBackgroundColor];
    tv.textContainerInset = NSMakeSize(8, 8);
    tv.autoresizingMask = NSViewWidthSizable;
    scroll.documentView = tv;
    [card3 addSubview:scroll];
    self.auditTextView = tv;

    page.hidden = YES;
    self.pageStatus = page;
}

#pragma mark - Window Construction

- (void)buildWindowIfNeeded {
    if (self.window) return;

    CGFloat W = 776.0;
    CGFloat H = 588.0;
    CGFloat sideW = 196.0;
    CGFloat contentW = W - sideW;

    NSRect frame = NSMakeRect(0, 0, W, H);
    NSWindowStyleMask style = NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskMiniaturizable | NSWindowStyleMaskFullSizeContentView;
    NSWindow* win = [[NSWindow alloc] initWithContentRect:frame styleMask:style backing:NSBackingStoreBuffered defer:NO];
    win.title = @"Workbench";
    win.titlebarAppearsTransparent = YES;
    win.titleVisibility = NSWindowTitleHidden;
    win.releasedWhenClosed = NO;
    win.delegate = self;
    [win center];

    WBFlippedView* root = [[WBFlippedView alloc] initWithFrame:frame];
    win.contentView = root;

    // Frosted Left Sidebar
    NSVisualEffectView* sidebar = [[NSVisualEffectView alloc] initWithFrame:NSMakeRect(0, 0, sideW, H)];
    sidebar.material = NSVisualEffectMaterialSidebar;
    sidebar.blendingMode = NSVisualEffectBlendingModeBehindWindow;
    sidebar.state = NSVisualEffectStateFollowsWindowActiveState;
    [root addSubview:sidebar];

    WBFlippedView* sideContent = [[WBFlippedView alloc] initWithFrame:sidebar.bounds];
    [sidebar addSubview:sideContent];

    NSTextField* brand = [NSTextField labelWithString:@"Workbench"];
    brand.font = [NSFont systemFontOfSize:17 weight:NSFontWeightBold];
    brand.frame = NSMakeRect(16, 44, 120, 22);
    [sideContent addSubview:brand];

    self.versionBadge = [NSTextField labelWithString:@"v0.5.0"];
    self.versionBadge.font = [NSFont monospacedSystemFontOfSize:10.5 weight:NSFontWeightMedium];
    self.versionBadge.textColor = [NSColor secondaryLabelColor];
    self.versionBadge.frame = NSMakeRect(120, 48, 60, 16);
    [sideContent addSubview:self.versionBadge];

    self.navProjectsBtn = [self makeSidebarButtonAtY:84 title:@"  快捷启动" symbol:@"bolt.fill" tag:0];
    self.navSkillsBtn   = [self makeSidebarButtonAtY:122 title:@"  Skill 中心" symbol:@"sparkles" tag:1];
    self.navStatusBtn   = [self makeSidebarButtonAtY:160 title:@"  状态与安全" symbol:@"shield.lefthalf.filled" tag:2];
    [sideContent addSubview:self.navProjectsBtn];
    [sideContent addSubview:self.navSkillsBtn];
    [sideContent addSubview:self.navStatusBtn];

    self.toastLabel = [NSTextField labelWithString:@""];
    self.toastLabel.font = [NSFont systemFontOfSize:11 weight:NSFontWeightMedium];
    self.toastLabel.textColor = [NSColor systemGreenColor];
    self.toastLabel.lineBreakMode = NSLineBreakByTruncatingTail;
    self.toastLabel.frame = NSMakeRect(16, H - 80, sideW - 32, 32);
    self.toastLabel.hidden = YES;
    [sideContent addSubview:self.toastLabel];

    NSButton* stopBtn = [NSButton buttonWithTitle:@"立即急停 (Stop)" target:self action:@selector(onEmergencyStop:)];
    stopBtn.bezelStyle = NSBezelStyleRounded;
    if (@available(macOS 11.0, *)) {
        stopBtn.hasDestructiveAction = YES;
        stopBtn.bezelColor = [NSColor systemRedColor];
    }
    stopBtn.frame = NSMakeRect(14, H - 44, sideW - 28, 30);
    [sideContent addSubview:stopBtn];

    // Right content container
    NSView* divider = [[NSView alloc] initWithFrame:NSMakeRect(sideW, 0, 1, H)];
    divider.wantsLayer = YES;
    divider.layer.backgroundColor = [[NSColor separatorColor] CGColor];
    [root addSubview:divider];

    NSView* rightContainer = [[NSView alloc] initWithFrame:NSMakeRect(sideW + 1, 0, contentW - 1, H)];
    rightContainer.wantsLayer = YES;
    rightContainer.layer.backgroundColor = [[NSColor windowBackgroundColor] CGColor];
    [root addSubview:rightContainer];

    [self buildProjectsPageWithWidth:contentW - 1 height:H];
    [self buildSkillsPageWithWidth:contentW - 1 height:H];
    [self buildStatusPageWithWidth:contentW - 1 height:H];
    [rightContainer addSubview:self.pageProjects];
    [rightContainer addSubview:self.pageSkills];
    [rightContainer addSubview:self.pageStatus];

    self.window = win;
    [self selectPage:0];
}

- (void)showAndActivate {
    [self buildWindowIfNeeded];
    [self refreshState];
    [self reloadSkills];
    [self reloadProjects];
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

#pragma mark - Data Loading & Actions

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
        self.transportLabel.stringValue = @"本地通信通道：文件队列兼容模式";
    }

    BOOL ax = [st[@"accessibility"] boolValue];
    [self setDot:self.axDot color:(ax ? [NSColor systemGreenColor] : [NSColor systemRedColor])];
    self.axLabel.stringValue = ax ? @"辅助功能权限：已授权" : @"辅助功能权限：未授权";

    BOOL scr = [st[@"screenCapture"] boolValue];
    [self setDot:self.screenDot color:(scr ? [NSColor systemGreenColor] : [NSColor systemOrangeColor])];
    self.screenLabel.stringValue = scr ? @"屏幕录制权限：已授权" : @"屏幕录制权限：未授权";

    BOOL cdp = [st[@"chromeCDP"] boolValue];
    [self setDot:self.cdpDot color:(cdp ? [NSColor systemGreenColor] : [NSColor systemGrayColor])];
    self.cdpLabel.stringValue = cdp ? @"Chrome 调试端口 (9222)：已连接" : @"Chrome 调试端口 (9222)：未检测到";

    self.anyAppCheck.state = [st[@"anyApp"] boolValue] ? NSControlStateValueOn : NSControlStateValueOff;
    self.hudCheck.state = [st[@"hudEnabled"] boolValue] ? NSControlStateValueOn : NSControlStateValueOff;

    self.binaryPathLabel.stringValue = [NSString stringWithFormat:@"程序：%@", st[@"binaryPath"] ?: @"-"];
    self.configPathLabel.stringValue = [NSString stringWithFormat:@"配置：%@", st[@"configPath"] ?: @"-"];

    self.cachedGeminiCmd = st[@"geminiMcpCopy"] ?: @"";
    self.cachedMcpJson = st[@"mcpJsonSnippet"] ?: @"";
    self.cachedRuntimeDir = st[@"runtimeDir"] ?: @"";
    self.cachedSkillsDir = st[@"skillsDir"] ?: @"";
    self.cachedLogFile = st[@"logFile"] ?: @"";

    NSArray* lines = st[@"auditLines"];
    if ([lines isKindOfClass:[NSArray class]] && lines.count > 0) {
        self.auditTextView.string = [lines componentsJoinedByString:@"\n"];
    } else {
        self.auditTextView.string = @"暂无审计记录。";
    }
}

- (void)reloadProjects {
    char* raw = wb_go_ui_list_projects_json();
    if (!raw) return;
    NSData* data = [NSData dataWithBytes:raw length:strlen(raw)];
    free(raw);
    NSArray* arr = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
    self.projectsList = [arr isKindOfClass:[NSArray class]] ? arr : @[];
    [self.projectTable reloadData];

    if (self.projectsList.count > 0 && self.selectedProjectID.length == 0) {
        [self.projectTable selectRowIndexes:[NSIndexSet indexSetWithIndex:0] byExtendingSelection:NO];
        [self populateProjectEditor:self.projectsList[0]];
    }
}

- (void)populateProjectEditor:(NSDictionary*)card {
    if (![card isKindOfClass:[NSDictionary class]]) return;
    self.selectedProjectID = card[@"id"] ?: @"";
    self.projNameField.stringValue = card[@"name"] ?: @"";
    self.projFolderField.stringValue = card[@"folderPath"] ?: @"";
    self.projPromptView.string = card[@"promptTemplate"] ?: @"";
    self.projAutoPasteCheck.state = [card[@"autoPaste"] boolValue] ? NSControlStateValueOn : NSControlStateValueOff;

    NSString* sk = card[@"skillName"] ?: @"";
    if (sk.length > 0 && [self.projSkillPopup itemWithTitle:sk]) {
        [self.projSkillPopup selectItemWithTitle:sk];
    } else {
        [self.projSkillPopup selectItemAtIndex:0];
    }
}

- (void)onNewProject:(id)sender {
    self.selectedProjectID = @"";
    self.projNameField.stringValue = @"";
    self.projFolderField.stringValue = @"";
    self.projPromptView.string = @"检查该项目目录并帮我继续处理：";
    self.projAutoPasteCheck.state = NSControlStateValueOff;
    [self.projectTable deselectAll:nil];
    [self.window makeFirstResponder:self.projNameField];
}

- (void)onPickProjectFolder:(id)sender {
    NSOpenPanel* panel = [NSOpenPanel openPanel];
    panel.canChooseDirectories = YES;
    panel.canChooseFiles = NO;
    panel.allowsMultipleSelection = NO;
    if ([panel runModal] == NSModalResponseOK && panel.URL) {
        self.projFolderField.stringValue = panel.URL.path;
        if (self.projNameField.stringValue.length == 0) {
            self.projNameField.stringValue = panel.URL.lastPathComponent ?: @"";
        }
    }
}

- (BOOL)saveCurrentProjectQuietly {
    NSString* sk = self.projSkillPopup.indexOfSelectedItem > 0 ? self.projSkillPopup.titleOfSelectedItem : @"";
    NSDictionary* payload = @{
        @"id": self.selectedProjectID ?: @"",
        @"name": self.projNameField.stringValue ?: @"",
        @"folderPath": self.projFolderField.stringValue ?: @"",
        @"skillName": sk ?: @"",
        @"promptTemplate": self.projPromptView.string ?: @"",
        @"autoPaste": @(self.projAutoPasteCheck.state == NSControlStateValueOn)
    };
    NSData* jsonData = [NSJSONSerialization dataWithJSONObject:payload options:0 error:nil];
    NSString* jsonStr = [[NSString alloc] initWithData:jsonData encoding:NSUTF8StringEncoding];
    char* rawRes = wb_go_ui_save_project_json((char*)[jsonStr UTF8String]);
    if (!rawRes) return NO;
    NSData* resData = [NSData dataWithBytes:rawRes length:strlen(rawRes)];
    free(rawRes);
    NSDictionary* res = [NSJSONSerialization JSONObjectWithData:resData options:0 error:nil];
    if (![res isKindOfClass:[NSDictionary class]] || ![res[@"ok"] boolValue]) {
        [self showToast:(res[@"error"] ?: @"保存失败")];
        return NO;
    }
    NSDictionary* saved = res[@"project"];
    if ([saved isKindOfClass:[NSDictionary class]] && saved[@"id"]) {
        self.selectedProjectID = saved[@"id"];
    }
    [self reloadProjects];
    return YES;
}

- (void)onSaveProject:(id)sender {
    if ([self saveCurrentProjectQuietly]) {
        [self showToast:@"已保存项目卡片"];
    }
}

- (void)onDeleteProject:(id)sender {
    if (self.selectedProjectID.length == 0) return;
    if (wb_go_ui_delete_project((char*)[self.selectedProjectID UTF8String])) {
        self.selectedProjectID = @"";
        [self reloadProjects];
        if (self.projectsList.count == 0) {
            [self onNewProject:nil];
        }
        [self showToast:@"已删除项目"];
    }
}

- (void)onLaunchProject:(id)sender {
    if (![self saveCurrentProjectQuietly]) return;
    BOOL autoPaste = (self.projAutoPasteCheck.state == NSControlStateValueOn);
    char* raw = wb_go_ui_launch_project_json((char*)[self.selectedProjectID UTF8String], autoPaste);
    if (!raw) return;
    NSData* data = [NSData dataWithBytes:raw length:strlen(raw)];
    free(raw);
    NSDictionary* res = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
    if ([res isKindOfClass:[NSDictionary class]] && [res[@"ok"] boolValue]) {
        [self showToast:(res[@"message"] ?: @"已启动")];
    } else {
        [self showToast:(res[@"error"] ?: @"启动失败")];
    }
}

- (void)reloadSkills {
    char* raw = wb_go_ui_list_skills_json();
    if (!raw) return;
    NSData* data = [NSData dataWithBytes:raw length:strlen(raw)];
    free(raw);
    NSArray* arr = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
    self.skillsList = [arr isKindOfClass:[NSArray class]] ? arr : @[];
    [self.skillTable reloadData];

    // Sync skill dropdown on Launcher page
    NSString* prevSel = self.projSkillPopup.titleOfSelectedItem;
    [self.projSkillPopup removeAllItems];
    [self.projSkillPopup addItemWithTitle:@"（不关联技能）"];
    for (NSDictionary* sk in self.skillsList) {
        if ([sk[@"enabled"] boolValue] && [sk[@"name"] length] > 0) {
            [self.projSkillPopup addItemWithTitle:sk[@"name"]];
        }
    }
    if (prevSel.length > 0 && [self.projSkillPopup itemWithTitle:prevSel]) {
        [self.projSkillPopup selectItemWithTitle:prevSel];
    }

    if (self.skillsList.count > 0 && self.selectedSkillName.length == 0) {
        [self.skillTable selectRowIndexes:[NSIndexSet indexSetWithIndex:0] byExtendingSelection:NO];
        [self loadSkillDetail:self.skillsList[0][@"name"]];
    }
}

- (void)loadSkillDetail:(NSString*)skillName {
    if (skillName.length == 0) return;
    char* raw = wb_go_ui_read_skill_json((char*)[skillName UTF8String]);
    if (!raw) return;
    NSData* data = [NSData dataWithBytes:raw length:strlen(raw)];
    free(raw);
    NSDictionary* info = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
    if (![info isKindOfClass:[NSDictionary class]] || !info[@"name"]) return;

    self.selectedSkillName = info[@"name"];
    BOOL builtIn = [info[@"builtIn"] boolValue];
    NSString* src = [info[@"sourceUrl"] length] > 0 ? info[@"sourceUrl"] : (builtIn ? @"插件内置" : @"本地导入");
    NSString* sha = [info[@"sha256"] length] > 12 ? [info[@"sha256"] substringToIndex:12] : (info[@"sha256"] ?: @"-");
    self.skillTitleLabel.stringValue = info[@"name"];
    self.skillMetaLabel.stringValue = [NSString stringWithFormat:@"%@ · sha256:%@", src, sha];
    self.skillPreviewView.string = info[@"content"] ?: @"";
}

- (void)onSkillSwitchChanged:(NSSwitch*)sender {
    NSInteger row = sender.tag;
    if (row < 0 || (NSUInteger)row >= self.skillsList.count) return;
    NSString* name = self.skillsList[(NSUInteger)row][@"name"];
    BOOL enabled = (sender.state == NSControlStateValueOn);
    if (wb_go_ui_toggle_skill((char*)[name UTF8String], enabled)) {
        [self reloadSkills];
        [self showToast:(enabled ? @"已启用技能（自动注入 MCP）" : @"已停用技能")];
    }
}

- (void)onImportLocalSkill:(id)sender {
    NSOpenPanel* panel = [NSOpenPanel openPanel];
    panel.canChooseFiles = YES;
    panel.canChooseDirectories = NO;
    panel.allowsMultipleSelection = NO;
    panel.message = @"选择本地 SKILL.md 文件";
    if ([panel runModal] != NSModalResponseOK || !panel.URL) return;

    NSString* content = [NSString stringWithContentsOfURL:panel.URL encoding:NSUTF8StringEncoding error:nil];
    if (content.length == 0) {
        [self showToast:@"文件为空或不可读"];
        return;
    }
    NSString* fallbackName = panel.URL.URLByDeletingLastPathComponent.lastPathComponent ?: @"custom-skill";
    char* rawInst = wb_go_ui_install_skill_json((char*)[fallbackName UTF8String], (char*)"", (char*)[content UTF8String]);
    if (!rawInst) return;
    NSData* instData = [NSData dataWithBytes:rawInst length:strlen(rawInst)];
    free(rawInst);
    NSDictionary* res = [NSJSONSerialization JSONObjectWithData:instData options:0 error:nil];
    if ([res isKindOfClass:[NSDictionary class]] && [res[@"ok"] boolValue]) {
        NSString* installedName = res[@"skill"][@"name"] ?: fallbackName;
        self.selectedSkillName = installedName;
        [self reloadSkills];
        [self loadSkillDetail:installedName];
        [self showToast:@"已导入本地 Skill"];
    } else {
        [self showToast:(res[@"error"] ?: @"导入失败")];
    }
}

- (void)onImportRemoteSkill:(id)sender {
    NSAlert* prompt = [[NSAlert alloc] init];
    prompt.messageText = @"从 GitHub URL 导入 Skill";
    prompt.informativeText = @"仅支持公开 GitHub / Gist 的 SKILL.md 链接；导入前会先拉取源码预览并核对哈希。";
    [prompt addButtonWithTitle:@"拉取并预览"];
    [prompt addButtonWithTitle:@"取消"];

    NSTextField* input = [[NSTextField alloc] initWithFrame:NSMakeRect(0, 0, 420, 24)];
    input.placeholderString = @"粘贴 GitHub SKILL.md 链接";
    prompt.accessoryView = input;

    if ([prompt runModal] != NSAlertFirstButtonReturn) return;
    NSString* urlStr = [input.stringValue stringByTrimmingCharactersInSet:[NSCharacterSet whitespaceAndNewlineCharacterSet]];
    if (urlStr.length == 0) return;

    char* rawPrev = wb_go_ui_preview_remote_skill_json((char*)[urlStr UTF8String]);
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
    confirm.informativeText = [NSString stringWithFormat:@"来源: %@\nSHA-256: %@\n请核对下方内容，确认无误后再保存到本机。", resolvedURL, sha256];
    [confirm addButtonWithTitle:@"确认导入"];
    [confirm addButtonWithTitle:@"取消"];

    NSScrollView* scroll = [[NSScrollView alloc] initWithFrame:NSMakeRect(0, 0, 460, 220)];
    scroll.hasVerticalScroller = YES;
    scroll.borderType = NSBezelBorder;
    NSTextView* tv = [[NSTextView alloc] initWithFrame:NSMakeRect(0, 0, 444, 220)];
    tv.editable = NO;
    tv.font = [NSFont monospacedSystemFontOfSize:11 weight:NSFontWeightRegular];
    tv.textContainerInset = NSMakeSize(8, 8);
    tv.string = content;
    scroll.documentView = tv;
    confirm.accessoryView = scroll;

    if ([confirm runModal] != NSAlertFirstButtonReturn) return;

    char* rawInst = wb_go_ui_install_skill_json((char*)[skillName UTF8String], (char*)[resolvedURL UTF8String], (char*)[content UTF8String]);
    if (!rawInst) return;
    NSData* instData = [NSData dataWithBytes:rawInst length:strlen(rawInst)];
    free(rawInst);
    NSDictionary* instRes = [NSJSONSerialization JSONObjectWithData:instData options:0 error:nil];
    if ([instRes isKindOfClass:[NSDictionary class]] && [instRes[@"ok"] boolValue]) {
        NSString* installedName = instRes[@"skill"][@"name"] ?: skillName;
        self.selectedSkillName = installedName;
        [self reloadSkills];
        [self loadSkillDetail:installedName];
        [self showToast:@"Skill 导入成功"];
    } else {
        [self showToast:(instRes[@"error"] ?: @"Skill 导入失败")];
    }
}

- (void)onOpenSkillsDir:(id)sender {
    if (self.cachedSkillsDir.length > 0) {
        [[NSFileManager defaultManager] createDirectoryAtPath:self.cachedSkillsDir withIntermediateDirectories:YES attributes:nil error:nil];
        [[NSWorkspace sharedWorkspace] openURL:[NSURL fileURLWithPath:self.cachedSkillsDir]];
    }
}

- (void)onDeleteSkill:(id)sender {
    if (self.selectedSkillName.length == 0) return;
    if (wb_go_ui_delete_skill((char*)[self.selectedSkillName UTF8String])) {
        self.selectedSkillName = @"";
        self.skillTitleLabel.stringValue = @"选择一个 Skill";
        self.skillMetaLabel.stringValue = @"";
        self.skillPreviewView.string = @"";
        [self reloadSkills];
        [self showToast:@"已删除 Skill"];
    }
}

#pragma mark - NSTableViewDataSource / Delegate

- (NSInteger)numberOfRowsInTableView:(NSTableView*)tableView {
    if (tableView == self.projectTable) return (NSInteger)self.projectsList.count;
    if (tableView == self.skillTable) return (NSInteger)self.skillsList.count;
    return 0;
}

- (NSView*)tableView:(NSTableView*)tableView viewForTableColumn:(NSTableColumn*)tableColumn row:(NSInteger)row {
    if (tableView == self.projectTable && row >= 0 && (NSUInteger)row < self.projectsList.count) {
        NSDictionary* item = self.projectsList[(NSUInteger)row];
        WBFlippedView* cell = [[WBFlippedView alloc] initWithFrame:NSMakeRect(0, 0, tableColumn.width, 46)];
        NSTextField* t1 = [NSTextField labelWithString:(item[@"name"] ?: @"未命名")];
        t1.font = [NSFont systemFontOfSize:13 weight:NSFontWeightMedium];
        t1.lineBreakMode = NSLineBreakByTruncatingTail;
        t1.frame = NSMakeRect(10, 6, tableColumn.width - 20, 17);
        [cell addSubview:t1];

        NSTextField* t2 = [NSTextField labelWithString:(item[@"folderPath"] ?: @"")];
        t2.font = [NSFont systemFontOfSize:10.5];
        t2.textColor = [NSColor secondaryLabelColor];
        t2.lineBreakMode = NSLineBreakByTruncatingHead;
        t2.frame = NSMakeRect(10, 25, tableColumn.width - 20, 14);
        [cell addSubview:t2];
        return cell;
    }

    if (tableView == self.skillTable && row >= 0 && (NSUInteger)row < self.skillsList.count) {
        NSDictionary* item = self.skillsList[(NSUInteger)row];
        BOOL en = [item[@"enabled"] boolValue];
        WBFlippedView* cell = [[WBFlippedView alloc] initWithFrame:NSMakeRect(0, 0, tableColumn.width, 52)];

        NSTextField* t1 = [NSTextField labelWithString:(item[@"name"] ?: @"")];
        t1.font = [NSFont systemFontOfSize:13 weight:NSFontWeightSemibold];
        t1.lineBreakMode = NSLineBreakByTruncatingTail;
        t1.frame = NSMakeRect(10, 7, tableColumn.width - 60, 17);
        [cell addSubview:t1];

        NSString* desc = item[@"description"] ?: @"";
        if (desc.length == 0) desc = en ? @"已启用 · 自动注入 MCP" : @"已停用";
        NSTextField* t2 = [NSTextField labelWithString:desc];
        t2.font = [NSFont systemFontOfSize:10.5];
        t2.textColor = [NSColor secondaryLabelColor];
        t2.lineBreakMode = NSLineBreakByTruncatingTail;
        t2.frame = NSMakeRect(10, 27, tableColumn.width - 60, 14);
        [cell addSubview:t2];

        NSSwitch* sw = [[NSSwitch alloc] initWithFrame:NSMakeRect(tableColumn.width - 48, 15, 38, 22)];
        sw.controlSize = NSControlSizeMini;
        sw.state = en ? NSControlStateValueOn : NSControlStateValueOff;
        sw.tag = row;
        sw.target = self;
        sw.action = @selector(onSkillSwitchChanged:);
        [cell addSubview:sw];
        return cell;
    }
    return nil;
}

- (void)tableViewSelectionDidChange:(NSNotification*)notification {
    NSTableView* tv = notification.object;
    NSInteger row = tv.selectedRow;
    if (tv == self.projectTable && row >= 0 && (NSUInteger)row < self.projectsList.count) {
        [self populateProjectEditor:self.projectsList[(NSUInteger)row]];
    } else if (tv == self.skillTable && row >= 0 && (NSUInteger)row < self.skillsList.count) {
        [self loadSkillDetail:self.skillsList[(NSUInteger)row][@"name"]];
    }
}

#pragma mark - Status & Safety Actions

- (void)onRefreshClick:(id)sender {
    [self refreshState];
    [self showToast:@"状态已刷新"];
}

- (void)onOpenAXSettings:(id)sender {
    [[NSWorkspace sharedWorkspace] openURL:[NSURL URLWithString:@"x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility"]];
}

- (void)onOpenScreenSettings:(id)sender {
    [[NSWorkspace sharedWorkspace] openURL:[NSURL URLWithString:@"x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture"]];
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
