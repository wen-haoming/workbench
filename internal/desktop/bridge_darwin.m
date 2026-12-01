#import <Cocoa/Cocoa.h>
#import <ApplicationServices/ApplicationServices.h>
#import <CoreGraphics/CoreGraphics.h>
#import <ScreenCaptureKit/ScreenCaptureKit.h>
#import <ImageIO/ImageIO.h>
#import <UniformTypeIdentifiers/UniformTypeIdentifiers.h>
#import <Vision/Vision.h>
#include "bridge_darwin.h"
#include "ui_darwin.h"
#include <stdlib.h>
#include <string.h>

static char* dup_json_object(id obj) {
    if (!obj) return strdup("null");
    NSError* err = nil;
    NSData* data = [NSJSONSerialization dataWithJSONObject:obj options:0 error:&err];
    if (!data || err) return strdup("null");
    char* buf = (char*)malloc(data.length + 1);
    if (!buf) return NULL;
    memcpy(buf, data.bytes, data.length);
    buf[data.length] = '\0';
    return buf;
}

static void write_err(char* buf, int len, NSString* msg) {
    if (!buf || len <= 0) return;
    const char* utf8 = msg ? [msg UTF8String] : "unknown error";
    if (!utf8) utf8 = "unknown error";
    strncpy(buf, utf8, (size_t)len - 1);
    buf[len - 1] = '\0';
}

bool wb_ax_is_trusted(void) {
    return AXIsProcessTrusted();
}

bool wb_ax_request_trust_prompt(void) {
    @autoreleasepool {
        NSDictionary* opts = @{(__bridge id)kAXTrustedCheckOptionPrompt: @YES};
        return AXIsProcessTrustedWithOptions((__bridge CFDictionaryRef)opts);
    }
}

bool wb_screen_capture_preflight(void) {
    if (@available(macOS 10.15, *)) {
        return CGPreflightScreenCaptureAccess();
    }
    return true;
}

char* wb_list_running_apps_json(void) {
    @autoreleasepool {
        NSMutableArray* arr = [NSMutableArray array];
        NSMutableDictionary<NSNumber*,NSRunningApplication*>* apps = [NSMutableDictionary dictionary];
        for (NSRunningApplication* app in [[NSWorkspace sharedWorkspace] runningApplications]) {
            if (!app.terminated) apps[@(app.processIdentifier)] = app;
        }

        // A background LaunchAgent can observe the WindowServer before NSWorkspace
        // delivers the application-launch notification to its cached list.
        CFArrayRef windowInfo = CGWindowListCopyWindowInfo(kCGWindowListOptionOnScreenOnly |
                                                         kCGWindowListExcludeDesktopElements,
                                                         kCGNullWindowID);
        NSArray<NSDictionary*>* windows = windowInfo ? CFBridgingRelease(windowInfo) : @[];
        for (NSDictionary* window in windows) {
            NSNumber* pid = window[(id)kCGWindowOwnerPID];
            if (!pid || pid.intValue <= 0 || apps[pid]) continue;
            NSRunningApplication* app = [NSRunningApplication runningApplicationWithProcessIdentifier:pid.intValue];
            if (app && !app.terminated) apps[pid] = app;
        }

        for (NSNumber* pid in [apps.allKeys sortedArrayUsingSelector:@selector(compare:)]) {
            NSRunningApplication* app = apps[pid];
            if (!app.bundleIdentifier || app.bundleIdentifier.length == 0) continue;
            if (app.activationPolicy == NSApplicationActivationPolicyProhibited) continue;
            [arr addObject:@{
                @"bundleId": app.bundleIdentifier,
                @"name": app.localizedName ?: app.bundleIdentifier,
                @"pid": @(app.processIdentifier),
                @"active": [NSNumber numberWithBool:app.isActive],
                @"hidden": [NSNumber numberWithBool:app.isHidden],
                @"regular": [NSNumber numberWithBool:(app.activationPolicy == NSApplicationActivationPolicyRegular)]
            }];
        }
        return dup_json_object(arr);
    }
}

int wb_frontmost_pid(void) {
    @autoreleasepool {
        NSRunningApplication* front = [[NSWorkspace sharedWorkspace] frontmostApplication];
        return front ? (int)front.processIdentifier : 0;
    }
}

bool wb_activate_pid(int pid) {
    @autoreleasepool {
        NSRunningApplication* app = [NSRunningApplication runningApplicationWithProcessIdentifier:(pid_t)pid];
        if (!app) return false;
        bool ok = false;
        if (@available(macOS 14.0, *)) {
            ok = [app activateWithOptions:NSApplicationActivateAllWindows];
        } else {
            ok = [app activateWithOptions:0];
        }
        // Background LSUIElement LaunchAgents on macOS 14+ may have activateWithOptions ignored;
        // use Accessibility kAXFrontmostAttribute + kAXRaiseAction to reliably bring the target app forward.
        AXUIElementRef appElem = AXUIElementCreateApplication((pid_t)pid);
        if (appElem) {
            AXUIElementSetMessagingTimeout(appElem, 0.35f);
            if (AXUIElementSetAttributeValue(appElem, kAXFrontmostAttribute, kCFBooleanTrue) == kAXErrorSuccess) {
                ok = true;
            }
            CFTypeRef winRef = NULL;
            if (AXUIElementCopyAttributeValue(appElem, kAXFocusedWindowAttribute, &winRef) == kAXErrorSuccess && winRef) {
                AXUIElementPerformAction((AXUIElementRef)winRef, kAXRaiseAction);
                CFRelease(winRef);
            } else if (AXUIElementCopyAttributeValue(appElem, kAXMainWindowAttribute, &winRef) == kAXErrorSuccess && winRef) {
                AXUIElementPerformAction((AXUIElementRef)winRef, kAXRaiseAction);
                CFRelease(winRef);
            }
            CFRelease(appElem);
        }
        return ok;
    }
}

bool wb_open_bundle_id(const char* bundle_id) {
    @autoreleasepool {
        if (!bundle_id) return false;
        NSString* bid = [NSString stringWithUTF8String:bundle_id];
        NSURL* url = [[NSWorkspace sharedWorkspace] URLForApplicationWithBundleIdentifier:bid];
        if (!url) return false;
        NSWorkspaceOpenConfiguration* cfg = [NSWorkspaceOpenConfiguration configuration];
        cfg.activates = YES;
        dispatch_semaphore_t sem = dispatch_semaphore_create(0);
        __block BOOL ok = NO;
        [[NSWorkspace sharedWorkspace] openApplicationAtURL:url configuration:cfg completionHandler:^(NSRunningApplication* _Nullable app, NSError* _Nullable error) {
            ok = (app != nil && error == nil);
            dispatch_semaphore_signal(sem);
        }];
        dispatch_semaphore_wait(sem, dispatch_time(DISPATCH_TIME_NOW, 5 * NSEC_PER_SEC));
        return ok;
    }
}

char* wb_resolve_app_bundle_id(const char* name_or_bundle_id) {
    @autoreleasepool {
        if (!name_or_bundle_id) return NULL;
        NSString* raw = [[NSString stringWithUTF8String:name_or_bundle_id] stringByTrimmingCharactersInSet:[NSCharacterSet whitespaceAndNewlineCharacterSet]];
        if (raw.length == 0) return NULL;

        // 1. Direct valid bundle ID lookup
        if ([[NSWorkspace sharedWorkspace] URLForApplicationWithBundleIdentifier:raw] != nil) {
            return strdup([raw UTF8String]);
        }

        // 2. Match against running applications (exact bundleId, exact name, then substring)
        NSString* lower = [raw lowercaseString];
        NSString* partialMatch = nil;
        for (NSRunningApplication* app in [[NSWorkspace sharedWorkspace] runningApplications]) {
            if (app.terminated || !app.bundleIdentifier || app.bundleIdentifier.length == 0) continue;
            if ([app.bundleIdentifier caseInsensitiveCompare:raw] == NSOrderedSame) {
                return strdup([app.bundleIdentifier UTF8String]);
            }
            NSString* locName = app.localizedName ?: @"";
            if ([locName caseInsensitiveCompare:raw] == NSOrderedSame) {
                return strdup([app.bundleIdentifier UTF8String]);
            }
            if (!partialMatch && app.activationPolicy == NSApplicationActivationPolicyRegular) {
                if ([[locName lowercaseString] containsString:lower] || [[app.bundleIdentifier lowercaseString] containsString:lower]) {
                    partialMatch = app.bundleIdentifier;
                }
            }
        }
        if (partialMatch) {
            return strdup([partialMatch UTF8String]);
        }

        // 3. Scan standard macOS application directories
        NSFileManager* fm = [NSFileManager defaultManager];
        NSArray<NSString*>* dirs = @[
            @"/Applications",
            @"/System/Applications",
            [NSHomeDirectory() stringByAppendingPathComponent:@"Applications"]
        ];
        NSString* appSuffix = [lower hasSuffix:@".app"] ? lower : [lower stringByAppendingString:@".app"];
        for (NSString* dir in dirs) {
            NSArray<NSString*>* entries = [fm contentsOfDirectoryAtPath:dir error:nil];
            for (NSString* entry in entries) {
                if (![[entry lowercaseString] hasSuffix:@".app"]) continue;
                NSString* fullPath = [dir stringByAppendingPathComponent:entry];
                NSBundle* bundle = [NSBundle bundleWithPath:fullPath];
                if (!bundle.bundleIdentifier || bundle.bundleIdentifier.length == 0) continue;
                NSString* displayName = [bundle objectForInfoDictionaryKey:@"CFBundleDisplayName"] ?: ([bundle objectForInfoDictionaryKey:@"CFBundleName"] ?: @"");
                if ([[entry lowercaseString] isEqualToString:appSuffix] || [displayName caseInsensitiveCompare:raw] == NSOrderedSame) {
                    return strdup([bundle.bundleIdentifier UTF8String]);
                }
                if (!partialMatch && ([[entry lowercaseString] containsString:lower] || [[displayName lowercaseString] containsString:lower])) {
                    partialMatch = bundle.bundleIdentifier;
                }
            }
        }
        if (partialMatch) {
            return strdup([partialMatch UTF8String]);
        }
        return NULL;
    }
}

char* wb_clipboard_get_text(void) {
    @autoreleasepool {
        NSPasteboard* pb = [NSPasteboard generalPasteboard];
        NSString* str = [pb stringForType:NSPasteboardTypeString];
        if (!str) return NULL;
        const char* utf8 = [str UTF8String];
        return utf8 ? strdup(utf8) : NULL;
    }
}

bool wb_clipboard_set_text(const char* text) {
    @autoreleasepool {
        NSPasteboard* pb = [NSPasteboard generalPasteboard];
        [pb clearContents];
        NSString* str = text ? [NSString stringWithUTF8String:text] : @"";
        return [pb setString:(str ?: @"") forType:NSPasteboardTypeString];
    }
}

static double scale_for_rect(CGRect rect) {
    CGPoint center = CGPointMake(CGRectGetMidX(rect), CGRectGetMidY(rect));
    // CoreGraphics uses top-left origin; NSScreen uses bottom-left origin.
    CGFloat mainH = CGDisplayBounds(CGMainDisplayID()).size.height;
    NSPoint nsCenter = NSMakePoint(center.x, mainH - center.y);
    for (NSScreen* s in [NSScreen screens]) {
        if (NSPointInRect(nsCenter, s.frame)) {
            return s.backingScaleFactor;
        }
    }
    NSScreen* mainScreen = [NSScreen mainScreen];
    return mainScreen ? mainScreen.backingScaleFactor : 2.0;
}

char* wb_list_windows_json(int target_pid) {
    @autoreleasepool {
        CFArrayRef list = CGWindowListCopyWindowInfo(kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements, kCGNullWindowID);
        if (!list) return strdup("[]");
        NSArray* windows = CFBridgingRelease(list);
        NSMutableArray* out = [NSMutableArray array];
        int frontPID = wb_frontmost_pid();

        for (NSDictionary* info in windows) {
            NSNumber* pidNum = info[(id)kCGWindowOwnerPID];
            if (!pidNum) continue;
            int pid = pidNum.intValue;
            if (target_pid > 0 && pid != target_pid) continue;

            NSNumber* layerNum = info[(id)kCGWindowLayer];
            if (layerNum && layerNum.intValue != 0) continue;

            NSDictionary* boundsDict = info[(id)kCGWindowBounds];
            CGRect bounds = CGRectZero;
            if (!boundsDict || !CGRectMakeWithDictionaryRepresentation((CFDictionaryRef)boundsDict, &bounds)) continue;
            if (bounds.size.width < 10 || bounds.size.height < 10) continue;

            NSNumber* widNum = info[(id)kCGWindowNumber];
            NSString* title = info[(id)kCGWindowName] ?: @"";
            NSString* owner = info[(id)kCGWindowOwnerName] ?: @"";
            NSRunningApplication* app = [NSRunningApplication runningApplicationWithProcessIdentifier:(pid_t)pid];
            NSString* bundleId = app.bundleIdentifier ?: @"";
            double scale = scale_for_rect(bounds);

            [out addObject:@{
                @"windowId": widNum ?: @(0),
                @"pid": @(pid),
                @"bundleId": bundleId,
                @"owner": owner,
                @"title": title,
                @"focused": [NSNumber numberWithBool:(pid == frontPID && out.count == 0)],
                @"scaleFactor": @(scale),
                @"bounds": @{
                    @"x": @(bounds.origin.x),
                    @"y": @(bounds.origin.y),
                    @"width": @(bounds.size.width),
                    @"height": @(bounds.size.height)
                }
            }];
        }
        return dup_json_object(out);
    }
}

bool wb_window_exists(uint32_t window_id, int* out_pid) {
    @autoreleasepool {
        CFArrayRef list = CGWindowListCopyWindowInfo(kCGWindowListOptionIncludingWindow, (CGWindowID)window_id);
        if (!list) return false;
        NSArray* windows = CFBridgingRelease(list);
        if (windows.count == 0) return false;
        NSDictionary* info = windows[0];
        if (out_pid) {
            NSNumber* pidNum = info[(id)kCGWindowOwnerPID];
            *out_pid = pidNum ? pidNum.intValue : 0;
        }
        return true;
    }
}

bool wb_is_point_occluded(uint32_t window_id, double screen_x, double screen_y) {
    @autoreleasepool {
        CFArrayRef list = CGWindowListCopyWindowInfo(kCGWindowListOptionOnScreenAboveWindow | kCGWindowListExcludeDesktopElements, (CGWindowID)window_id);
        if (!list) return false;
        NSArray* above = CFBridgingRelease(list);
        CGPoint pt = CGPointMake(screen_x, screen_y);
        for (NSDictionary* info in above) {
            NSNumber* layerNum = info[(id)kCGWindowLayer];
            if (layerNum && layerNum.intValue != 0) continue;
            NSNumber* alphaNum = info[(id)kCGWindowAlpha];
            if (alphaNum && alphaNum.doubleValue <= 0.01) continue;
            NSDictionary* boundsDict = info[(id)kCGWindowBounds];
            CGRect bounds = CGRectZero;
            if (boundsDict && CGRectMakeWithDictionaryRepresentation((CFDictionaryRef)boundsDict, &bounds)) {
                if (CGRectContainsPoint(bounds, pt)) {
                    return true;
                }
            }
        }
        return false;
    }
}

static NSString* ax_copy_string(AXUIElementRef elem, CFStringRef attr) {
    CFTypeRef val = NULL;
    if (AXUIElementCopyAttributeValue(elem, attr, &val) != kAXErrorSuccess || !val) return nil;
    NSString* res = nil;
    if (CFGetTypeID(val) == CFStringGetTypeID()) {
        res = [(__bridge NSString*)val copy];
    } else if (CFGetTypeID(val) == CFNumberGetTypeID()) {
        res = [(__bridge NSNumber*)val stringValue];
    } else if (CFGetTypeID(val) == CFBooleanGetTypeID()) {
        res = CFBooleanGetValue((CFBooleanRef)val) ? @"true" : @"false";
    }
    CFRelease(val);
    return res;
}

static bool ax_copy_bool(AXUIElementRef elem, CFStringRef attr, bool defVal) {
    CFTypeRef val = NULL;
    if (AXUIElementCopyAttributeValue(elem, attr, &val) != kAXErrorSuccess || !val) return defVal;
    bool res = defVal;
    if (CFGetTypeID(val) == CFBooleanGetTypeID()) {
        res = CFBooleanGetValue((CFBooleanRef)val);
    }
    CFRelease(val);
    return res;
}

static bool ax_copy_rect(AXUIElementRef elem, CGRect* out_rect) {
    CFTypeRef posVal = NULL;
    CFTypeRef sizeVal = NULL;
    if (AXUIElementCopyAttributeValue(elem, kAXPositionAttribute, &posVal) != kAXErrorSuccess || !posVal) return false;
    if (AXUIElementCopyAttributeValue(elem, kAXSizeAttribute, &sizeVal) != kAXErrorSuccess || !sizeVal) {
        CFRelease(posVal);
        return false;
    }
    CGPoint pt = CGPointZero;
    CGSize sz = CGSizeZero;
    bool ok = AXValueGetValue((AXValueRef)posVal, kAXValueCGPointType, &pt) &&
              AXValueGetValue((AXValueRef)sizeVal, kAXValueCGSizeType, &sz);
    CFRelease(posVal);
    CFRelease(sizeVal);
    if (ok && out_rect) {
        *out_rect = CGRectMake(pt.x, pt.y, sz.width, sz.height);
    }
    return ok;
}

static NSArray<NSString*>* ax_copy_actions(AXUIElementRef elem) {
    CFArrayRef actions = NULL;
    if (AXUIElementCopyActionNames(elem, &actions) != kAXErrorSuccess || !actions) return @[];
    NSArray* arr = CFBridgingRelease(actions);
    return arr ?: @[];
}

static NSArray<NSString*>* filter_useful_actions(NSArray<NSString*>* actions) {
    if (!actions || actions.count == 0) return @[];
    NSMutableArray<NSString*>* useful = [NSMutableArray array];
    for (NSString* a in actions) {
        if ([a isEqualToString:@"AXShowMenu"] || [a isEqualToString:@"AXScrollToVisible"]) continue;
        [useful addObject:a];
    }
    return useful;
}

static void traverse_ax(AXUIElementRef elem, NSArray<NSNumber*>* path, CGRect winBounds,
                        int depth, int maxElements, int* remaining, CFAbsoluteTime deadline, NSMutableArray* out) {
    if (out.count >= (NSUInteger)maxElements || depth > 48 || *remaining <= 0 || CFAbsoluteTimeGetCurrent() > deadline) return;
    --*remaining;

    NSString* role = ax_copy_string(elem, kAXRoleAttribute) ?: @"";
    CGRect bounds = CGRectZero;
    bool hasBounds = ax_copy_rect(elem, &bounds);

    // Prune collapsed/hidden subtrees (e.g. collapsed Electron sidebars with width <= 1 or height <= 1)
    bool isRootOrMenu = [role isEqualToString:@"AXWindow"] || [role isEqualToString:@"AXApplication"] ||
                        [role isEqualToString:@"AXMenu"] || [role isEqualToString:@"AXMenuBar"] ||
                        [role isEqualToString:@"AXPopUpButton"] || [role isEqualToString:@"AXSheet"];
    if (!isRootOrMenu && hasBounds && (bounds.size.width <= 1.0 || bounds.size.height <= 1.0)) {
        return;
    }
    // Prune virtualized off-screen table rows/cells outside the visible window viewport (e.g. WeCom/Electron lists)
    bool hasValidWinBounds = winBounds.size.width > 10.0 && winBounds.size.height > 10.0;
    bool inViewport = true;
    if (hasValidWinBounds && hasBounds && !isRootOrMenu) {
        CGRect paddedWin = CGRectInset(winBounds, -40.0, -40.0);
        inViewport = CGRectIntersectsRect(bounds, paddedWin);
        if (!inViewport && ([role isEqualToString:@"AXCell"] || [role isEqualToString:@"AXRow"])) {
            return;
        }
    }

    NSString* title = ax_copy_string(elem, kAXTitleAttribute) ?: @"";
    NSString* desc = ax_copy_string(elem, kAXDescriptionAttribute) ?: @"";
    NSString* ident = ax_copy_string(elem, kAXIdentifierAttribute) ?: @"";
    NSString* value = ax_copy_string(elem, kAXValueAttribute) ?: @"";
    bool enabled = ax_copy_bool(elem, kAXEnabledAttribute, true);
    bool focused = ax_copy_bool(elem, kAXFocusedAttribute, false);
    NSArray<NSString*>* rawActions = ax_copy_actions(elem);
    NSArray<NSString*>* actions = filter_useful_actions(rawActions);

    NSString* name = title.length > 0 ? title : (desc.length > 0 ? desc : ident);
    bool isUnnamedContainer = ([role isEqualToString:@"AXGroup"] || [role isEqualToString:@"AXGenericElement"] || [role isEqualToString:@"AXWebArea"] || [role isEqualToString:@"AXScrollArea"]) && name.length == 0 && value.length == 0;
    bool isDecorativeImage = [role isEqualToString:@"AXImage"] && name.length == 0 && value.length == 0 && !focused;
    bool isInteractiveRole = [role isEqualToString:@"AXTextField"] ||
                             [role isEqualToString:@"AXTextArea"] ||
                             [role isEqualToString:@"AXButton"] ||
                             [role isEqualToString:@"AXCheckBox"] ||
                             [role isEqualToString:@"AXRadioButton"] ||
                             [role isEqualToString:@"AXPopUpButton"] ||
                             [role isEqualToString:@"AXMenuItem"] ||
                             [role isEqualToString:@"AXComboBox"] ||
                             [role isEqualToString:@"AXTabGroup"] ||
                             [role isEqualToString:@"AXLink"] ||
                             [role isEqualToString:@"AXSlider"];
    bool isMeaningful = !isUnnamedContainer && !isDecorativeImage &&
                        (isInteractiveRole || focused || name.length > 0 || value.length > 0 ||
                         [role isEqualToString:@"AXStaticText"]);

    if (isMeaningful && ![role isEqualToString:@"AXWindow"] && ![role isEqualToString:@"AXApplication"]) {
        bool visibleOnScreen = !hasBounds || (bounds.size.width > 1.0 && bounds.size.height > 1.0 && inViewport);
        if (visibleOnScreen || focused) {
            if (value.length > 200) {
                value = [[value substringToIndex:200] stringByAppendingString:@"..."];
            }
            NSMutableDictionary* item = [NSMutableDictionary dictionaryWithDictionary:@{
                @"id": [NSString stringWithFormat:@"elem_%lu", (unsigned long)(out.count + 1)],
                @"role": role,
                @"name": name ?: @"",
                @"value": value ?: @"",
                @"enabled": [NSNumber numberWithBool:enabled],
                @"focused": [NSNumber numberWithBool:focused],
                @"actions": actions,
                @"path": path
            }];
            if (hasBounds && bounds.size.width > 0 && bounds.size.height > 0) {
                item[@"bounds"] = @{
                    @"x": @(round(bounds.origin.x)),
                    @"y": @(round(bounds.origin.y)),
                    @"width": @(round(bounds.size.width)),
                    @"height": @(round(bounds.size.height)),
                    @"localX": @(round(bounds.origin.x - winBounds.origin.x)),
                    @"localY": @(round(bounds.origin.y - winBounds.origin.y))
                };
            }
            [out addObject:item];
        }
    }

    CFTypeRef childrenRef = NULL;
    if (AXUIElementCopyAttributeValue(elem, kAXChildrenAttribute, &childrenRef) == kAXErrorSuccess && childrenRef) {
        NSArray* children = CFBridgingRelease(childrenRef);
        for (NSUInteger i = 0; i < children.count && out.count < (NSUInteger)maxElements && *remaining > 0; i++) {
            if (CFAbsoluteTimeGetCurrent() > deadline) break;
            AXUIElementRef child = (__bridge AXUIElementRef)children[i];
            NSArray<NSNumber*>* childPath = [path arrayByAddingObject:@(i)];
            traverse_ax(child, childPath, winBounds, depth + 1, maxElements, remaining, deadline, out);
        }
    }
}

static AXUIElementRef find_ax_window(AXUIElementRef appElem, uint32_t target_wid, CGRect* out_bounds, NSString** out_title) {
    CFTypeRef windowsRef = NULL;
    if (AXUIElementCopyAttributeValue(appElem, kAXWindowsAttribute, &windowsRef) != kAXErrorSuccess || !windowsRef) {
        return NULL;
    }
    NSArray* windows = CFBridgingRelease(windowsRef);
    if (windows.count == 0) return NULL;

    // Match by window bounds against CGWindowListCopyWindowInfo if target_wid > 0
    CGRect cgBounds = CGRectZero;
    bool hasCGBounds = false;
    if (target_wid > 0) {
        CFArrayRef list = CGWindowListCopyWindowInfo(kCGWindowListOptionIncludingWindow, (CGWindowID)target_wid);
        if (list) {
            NSArray* arr = CFBridgingRelease(list);
            if (arr.count > 0) {
                NSDictionary* bd = arr[0][(id)kCGWindowBounds];
                if (bd) hasCGBounds = CGRectMakeWithDictionaryRepresentation((CFDictionaryRef)bd, &cgBounds);
            }
        }
    }

    AXUIElementRef chosen = NULL;
    for (id wObj in windows) {
        AXUIElementRef w = (__bridge AXUIElementRef)wObj;
        CGRect b = CGRectZero;
        if (hasCGBounds && ax_copy_rect(w, &b)) {
            if (fabs(b.origin.x - cgBounds.origin.x) < 2.0 &&
                fabs(b.origin.y - cgBounds.origin.y) < 2.0 &&
                fabs(b.size.width - cgBounds.size.width) < 2.0 &&
                fabs(b.size.height - cgBounds.size.height) < 2.0) {
                chosen = w;
                CFRetain(chosen);
                if (out_bounds) *out_bounds = b;
                if (out_title) *out_title = ax_copy_string(w, kAXTitleAttribute) ?: @"";
                return chosen;
            }
        }
    }

    // Fallback: focused window or first window
    CFTypeRef focusedWin = NULL;
    if (AXUIElementCopyAttributeValue(appElem, kAXFocusedWindowAttribute, &focusedWin) == kAXErrorSuccess && focusedWin) {
        chosen = (AXUIElementRef)focusedWin; // already retained by CopyAttributeValue
    } else {
        chosen = (__bridge AXUIElementRef)windows[0];
        CFRetain(chosen);
    }
    if (out_bounds) ax_copy_rect(chosen, out_bounds);
    if (out_title) *out_title = ax_copy_string(chosen, kAXTitleAttribute) ?: @"";
    return chosen;
}

char* wb_inspect_window_ax_json(int pid, uint32_t window_id, int max_elements) {
    @autoreleasepool {
        if (!AXIsProcessTrusted()) {
            return dup_json_object(@{@"error": @"未授予 macOS 辅助功能权限（AXIsProcessTrusted=false）"});
        }
        AXUIElementRef appElem = AXUIElementCreateApplication((pid_t)pid);
        if (!appElem) {
            return dup_json_object(@{@"error": @"无法创建应用 AXUIElement"});
        }
        AXUIElementSetMessagingTimeout(appElem, 0.35f);
        // Prompt Electron/Chromium apps (Cursor, VS Code, Chrome, DevTools) to expose their DOM AX tree.
        AXUIElementSetAttributeValue(appElem, CFSTR("AXManualAccessibility"), kCFBooleanTrue);
        AXUIElementSetAttributeValue(appElem, CFSTR("AXEnhancedUserInterface"), kCFBooleanTrue);
        CGRect winBounds = CGRectZero;
        NSString* winTitle = @"";
        AXUIElementRef winElem = find_ax_window(appElem, window_id, &winBounds, &winTitle);
        if (!winElem) {
            CFRelease(appElem);
            return dup_json_object(@{@"error": @"未找到目标应用的可用窗口"});
        }
        if (max_elements <= 0) max_elements = 250;
        NSMutableArray* elements = [NSMutableArray array];
        int remaining = max_elements * 25;
        CFAbsoluteTime deadline = CFAbsoluteTimeGetCurrent() + 1.2;
        traverse_ax(winElem, @[], winBounds, 0, max_elements, &remaining, deadline, elements);
        CFRelease(winElem);
        CFRelease(appElem);

        return dup_json_object(@{
            @"pid": @(pid),
            @"windowId": @(window_id),
            @"title": winTitle ?: @"",
            @"bounds": @{
                @"x": @(winBounds.origin.x),
                @"y": @(winBounds.origin.y),
                @"width": @(winBounds.size.width),
                @"height": @(winBounds.size.height)
            },
            @"scaleFactor": @(scale_for_rect(winBounds)),
            @"elements": elements
        });
    }
}

static AXUIElementRef resolve_ax_path(int pid, uint32_t window_id, const int* path, int path_len) {
    AXUIElementRef appElem = AXUIElementCreateApplication((pid_t)pid);
    if (!appElem) return NULL;
    AXUIElementSetMessagingTimeout(appElem, 0.35f);
    AXUIElementRef cur = find_ax_window(appElem, window_id, NULL, NULL);
    CFRelease(appElem);
    if (!cur) return NULL;

    for (int i = 0; i < path_len; i++) {
        CFTypeRef childrenRef = NULL;
        if (AXUIElementCopyAttributeValue(cur, kAXChildrenAttribute, &childrenRef) != kAXErrorSuccess || !childrenRef) {
            CFRelease(cur);
            return NULL;
        }
        NSArray* children = CFBridgingRelease(childrenRef);
        int idx = path[i];
        if (idx < 0 || (NSUInteger)idx >= children.count) {
            CFRelease(cur);
            return NULL;
        }
        AXUIElementRef next = (__bridge AXUIElementRef)children[idx];
        CFRetain(next);
        CFRelease(cur);
        cur = next;
    }
    return cur;
}

bool wb_ax_press_path(int pid, uint32_t window_id, const int* path, int path_len, char* err_buf, int err_buf_len) {
    @autoreleasepool {
        AXUIElementRef elem = resolve_ax_path(pid, window_id, path, path_len);
        if (!elem) {
            write_err(err_buf, err_buf_len, @"控件路径已失效，请重新 desktop_inspect");
            return false;
        }
        AXError err = AXUIElementPerformAction(elem, kAXPressAction);
        if (err != kAXErrorSuccess) {
            err = AXUIElementPerformAction(elem, kAXConfirmAction);
        }
        CFRelease(elem);
        if (err != kAXErrorSuccess) {
            write_err(err_buf, err_buf_len, [NSString stringWithFormat:@"AXPress 失败 (AXError=%d)", (int)err]);
            return false;
        }
        return true;
    }
}

bool wb_ax_set_value_path(int pid, uint32_t window_id, const int* path, int path_len, const char* value, char* err_buf, int err_buf_len) {
    @autoreleasepool {
        AXUIElementRef elem = resolve_ax_path(pid, window_id, path, path_len);
        if (!elem) {
            write_err(err_buf, err_buf_len, @"控件路径已失效，请重新 desktop_inspect");
            return false;
        }
        NSString* str = value ? [NSString stringWithUTF8String:value] : @"";
        AXError err = AXUIElementSetAttributeValue(elem, kAXValueAttribute, (__bridge CFStringRef)str);
        CFRelease(elem);
        if (err != kAXErrorSuccess) {
            write_err(err_buf, err_buf_len, [NSString stringWithFormat:@"AXSetValue 失败 (AXError=%d)", (int)err]);
            return false;
        }
        return true;
    }
}

bool wb_ax_focus_path(int pid, uint32_t window_id, const int* path, int path_len, char* err_buf, int err_buf_len) {
    @autoreleasepool {
        AXUIElementRef elem = resolve_ax_path(pid, window_id, path, path_len);
        if (!elem) {
            write_err(err_buf, err_buf_len, @"控件路径已失效，请重新 desktop_inspect");
            return false;
        }
        AXError err = AXUIElementSetAttributeValue(elem, kAXFocusedAttribute, kCFBooleanTrue);
        CFRelease(elem);
        if (err != kAXErrorSuccess) {
            write_err(err_buf, err_buf_len, [NSString stringWithFormat:@"AXFocus 失败 (AXError=%d)", (int)err]);
            return false;
        }
        return true;
    }
}

bool wb_ax_click_menu_path(int pid, const char** items, int count, char* err_buf, int err_buf_len) {
    @autoreleasepool {
        if (!items || count <= 0) {
            write_err(err_buf, err_buf_len, @"菜单路径不能为空");
            return false;
        }
        AXUIElementRef appElem = AXUIElementCreateApplication((pid_t)pid);
        if (!appElem) {
            write_err(err_buf, err_buf_len, @"无法访问应用 AXUIElement");
            return false;
        }
        AXUIElementSetMessagingTimeout(appElem, 0.35f);
        CFTypeRef menuBarRef = NULL;
        if (AXUIElementCopyAttributeValue(appElem, kAXMenuBarAttribute, &menuBarRef) != kAXErrorSuccess || !menuBarRef) {
            CFRelease(appElem);
            write_err(err_buf, err_buf_len, @"应用没有可访问的菜单栏");
            return false;
        }
        CFRelease(appElem);

        AXUIElementRef cur = (AXUIElementRef)menuBarRef;
        for (int i = 0; i < count; i++) {
            NSString* target = [NSString stringWithUTF8String:items[i]];
            CFTypeRef childrenRef = NULL;
            if (AXUIElementCopyAttributeValue(cur, kAXChildrenAttribute, &childrenRef) != kAXErrorSuccess || !childrenRef) {
                CFRelease(cur);
                write_err(err_buf, err_buf_len, [NSString stringWithFormat:@"未找到菜单项: %@", target]);
                return false;
            }
            NSArray* children = CFBridgingRelease(childrenRef);
            AXUIElementRef matched = NULL;
            for (id cObj in children) {
                AXUIElementRef c = (__bridge AXUIElementRef)cObj;
                NSString* title = ax_copy_string(c, kAXTitleAttribute) ?: @"";
                if ([title caseInsensitiveCompare:target] == NSOrderedSame) {
                    matched = c;
                    CFRetain(matched);
                    break;
                }
            }
            // If cur is a MenuBarItem, its child is an AXMenu whose children are the items
            if (!matched && children.count == 1) {
                AXUIElementRef subMenu = (__bridge AXUIElementRef)children[0];
                CFTypeRef subChildrenRef = NULL;
                if (AXUIElementCopyAttributeValue(subMenu, kAXChildrenAttribute, &subChildrenRef) == kAXErrorSuccess && subChildrenRef) {
                    NSArray* subChildren = CFBridgingRelease(subChildrenRef);
                    for (id scObj in subChildren) {
                        AXUIElementRef sc = (__bridge AXUIElementRef)scObj;
                        NSString* title = ax_copy_string(sc, kAXTitleAttribute) ?: @"";
                        if ([title caseInsensitiveCompare:target] == NSOrderedSame) {
                            matched = sc;
                            CFRetain(matched);
                            break;
                        }
                    }
                }
            }
            CFRelease(cur);
            if (!matched) {
                write_err(err_buf, err_buf_len, [NSString stringWithFormat:@"未找到菜单项: %@", target]);
                return false;
            }
            cur = matched;
        }

        AXError err = AXUIElementPerformAction(cur, kAXPressAction);
        CFRelease(cur);
        if (err != kAXErrorSuccess) {
            write_err(err_buf, err_buf_len, [NSString stringWithFormat:@"菜单点击失败 (AXError=%d)", (int)err]);
            return false;
        }
        return true;
    }
}

bool wb_cg_get_cursor_pos(double* out_x, double* out_y) {
    CGEventRef ev = CGEventCreate(NULL);
    if (!ev) return false;
    CGPoint pt = CGEventGetLocation(ev);
    CFRelease(ev);
    if (out_x) *out_x = pt.x;
    if (out_y) *out_y = pt.y;
    return true;
}

bool wb_cg_warp_cursor(double screen_x, double screen_y) {
    CGError err = CGWarpMouseCursorPosition(CGPointMake(screen_x, screen_y));
    CGAssociateMouseAndMouseCursorPosition(true);
    return err == kCGErrorSuccess;
}

bool wb_cg_hover(double screen_x, double screen_y) {
    CGPoint pt = CGPointMake(screen_x, screen_y);
    CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
    CGEventRef move = CGEventCreateMouseEvent(src, kCGEventMouseMoved, pt, kCGMouseButtonLeft);
    if (move) { CGEventPost(kCGHIDEventTap, move); CFRelease(move); }
    if (src) CFRelease(src);
    return move != NULL;
}

bool wb_cg_click(double screen_x, double screen_y) {
    CGPoint pt = CGPointMake(screen_x, screen_y);
    CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
    CGEventRef move = CGEventCreateMouseEvent(src, kCGEventMouseMoved, pt, kCGMouseButtonLeft);
    CGEventRef down = CGEventCreateMouseEvent(src, kCGEventLeftMouseDown, pt, kCGMouseButtonLeft);
    CGEventRef up = CGEventCreateMouseEvent(src, kCGEventLeftMouseUp, pt, kCGMouseButtonLeft);
    if (move) { CGEventPost(kCGHIDEventTap, move); CFRelease(move); }
    if (down) { CGEventPost(kCGHIDEventTap, down); CFRelease(down); }
    usleep(20000);
    if (up) { CGEventPost(kCGHIDEventTap, up); CFRelease(up); }
    if (src) CFRelease(src);
    return down != NULL && up != NULL;
}

bool wb_cg_double_click(double screen_x, double screen_y) {
    CGPoint pt = CGPointMake(screen_x, screen_y);
    CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
    CGEventRef move = CGEventCreateMouseEvent(src, kCGEventMouseMoved, pt, kCGMouseButtonLeft);
    if (move) { CGEventPost(kCGHIDEventTap, move); CFRelease(move); }
    bool ok = true;
    for (int clickState = 1; clickState <= 2; clickState++) {
        CGEventRef down = CGEventCreateMouseEvent(src, kCGEventLeftMouseDown, pt, kCGMouseButtonLeft);
        CGEventRef up = CGEventCreateMouseEvent(src, kCGEventLeftMouseUp, pt, kCGMouseButtonLeft);
        if (!down || !up) {
            if (down) CFRelease(down);
            if (up) CFRelease(up);
            ok = false;
            break;
        }
        CGEventSetIntegerValueField(down, kCGMouseEventClickState, clickState);
        CGEventSetIntegerValueField(up, kCGMouseEventClickState, clickState);
        CGEventPost(kCGHIDEventTap, down);
        usleep(15000);
        CGEventPost(kCGHIDEventTap, up);
        CFRelease(down);
        CFRelease(up);
        if (clickState == 1) usleep(25000);
    }
    if (src) CFRelease(src);
    return ok;
}

bool wb_cg_right_click(double screen_x, double screen_y) {
    CGPoint pt = CGPointMake(screen_x, screen_y);
    CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
    CGEventRef move = CGEventCreateMouseEvent(src, kCGEventMouseMoved, pt, kCGMouseButtonRight);
    CGEventRef down = CGEventCreateMouseEvent(src, kCGEventRightMouseDown, pt, kCGMouseButtonRight);
    CGEventRef up = CGEventCreateMouseEvent(src, kCGEventRightMouseUp, pt, kCGMouseButtonRight);
    if (move) { CGEventPost(kCGHIDEventTap, move); CFRelease(move); }
    if (down) { CGEventPost(kCGHIDEventTap, down); CFRelease(down); }
    usleep(20000);
    if (up) { CGEventPost(kCGHIDEventTap, up); CFRelease(up); }
    if (src) CFRelease(src);
    return down != NULL && up != NULL;
}

bool wb_cg_drag(double from_x, double from_y, double to_x, double to_y) {
    CGPoint startPt = CGPointMake(from_x, from_y);
    CGPoint endPt = CGPointMake(to_x, to_y);
    CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
    CGEventRef move = CGEventCreateMouseEvent(src, kCGEventMouseMoved, startPt, kCGMouseButtonLeft);
    CGEventRef down = CGEventCreateMouseEvent(src, kCGEventLeftMouseDown, startPt, kCGMouseButtonLeft);
    if (!down) {
        if (move) CFRelease(move);
        if (src) CFRelease(src);
        return false;
    }
    if (move) { CGEventPost(kCGHIDEventTap, move); CFRelease(move); }
    usleep(15000);
    CGEventPost(kCGHIDEventTap, down);
    CFRelease(down);
    usleep(25000);

    const int steps = 10;
    for (int i = 1; i <= steps; i++) {
        double t = (double)i / (double)steps;
        CGPoint cur = CGPointMake(from_x + (to_x - from_x) * t, from_y + (to_y - from_y) * t);
        CGEventRef drag = CGEventCreateMouseEvent(src, kCGEventLeftMouseDragged, cur, kCGMouseButtonLeft);
        if (drag) { CGEventPost(kCGHIDEventTap, drag); CFRelease(drag); }
        usleep(12000);
    }

    CGEventRef up = CGEventCreateMouseEvent(src, kCGEventLeftMouseUp, endPt, kCGMouseButtonLeft);
    if (up) { CGEventPost(kCGHIDEventTap, up); CFRelease(up); }
    if (src) CFRelease(src);
    return up != NULL;
}

bool wb_cg_type_unicode(const uint16_t* utf16, int length) {
    if (!utf16 || length <= 0) return true;
    CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
    const int chunk = 20;
    for (int i = 0; i < length; i += chunk) {
        int n = length - i;
        if (n > chunk) n = chunk;
        CGEventRef down = CGEventCreateKeyboardEvent(src, 0, true);
        CGEventRef up = CGEventCreateKeyboardEvent(src, 0, false);
        if (!down || !up) {
            if (down) CFRelease(down);
            if (up) CFRelease(up);
            if (src) CFRelease(src);
            return false;
        }
        CGEventKeyboardSetUnicodeString(down, (UniCharCount)n, (const UniChar*)(utf16 + i));
        CGEventKeyboardSetUnicodeString(up, (UniCharCount)n, (const UniChar*)(utf16 + i));
        CGEventPost(kCGHIDEventTap, down);
        CGEventPost(kCGHIDEventTap, up);
        CFRelease(down);
        CFRelease(up);
        usleep(12000);
    }
    if (src) CFRelease(src);
    return true;
}

bool wb_cg_press_key(uint16_t keycode, uint64_t flags) {
    return wb_cg_press_key_pid(0, keycode, flags);
}

bool wb_cg_press_key_pid(int pid, uint16_t keycode, uint64_t flags) {
    CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
    CGEventRef down = CGEventCreateKeyboardEvent(src, (CGKeyCode)keycode, true);
    CGEventRef up = CGEventCreateKeyboardEvent(src, (CGKeyCode)keycode, false);
    if (!down || !up) {
        if (down) CFRelease(down);
        if (up) CFRelease(up);
        if (src) CFRelease(src);
        return false;
    }
    if (flags != 0) {
        CGEventSetFlags(down, (CGEventFlags)flags);
        CGEventSetFlags(up, (CGEventFlags)flags);
    }
    if (pid > 0) {
        CGEventPostToPid((pid_t)pid, down);
        usleep(18000);
        CGEventPostToPid((pid_t)pid, up);
    } else {
        CGEventPost(kCGHIDEventTap, down);
        usleep(15000);
        CGEventPost(kCGHIDEventTap, up);
    }
    CFRelease(down);
    CFRelease(up);
    if (src) CFRelease(src);
    return true;
}

bool wb_cg_scroll(double screen_x, double screen_y, int32_t delta_y, int32_t delta_x) {
    CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
    CGPoint pt = CGPointMake(screen_x, screen_y);
    CGEventRef move = CGEventCreateMouseEvent(src, kCGEventMouseMoved, pt, kCGMouseButtonLeft);
    if (move) { CGEventPost(kCGHIDEventTap, move); CFRelease(move); }
    CGEventRef scroll = CGEventCreateScrollWheelEvent(src, kCGScrollEventUnitLine, 2, delta_y, delta_x);
    if (!scroll) {
        if (src) CFRelease(src);
        return false;
    }
    CGEventPost(kCGHIDEventTap, scroll);
    CFRelease(scroll);
    if (src) CFRelease(src);
    return true;
}

static bool encode_cgimage_png(CGImageRef img, uint8_t** out_png, int* out_len, int* out_px_w, int* out_px_h) {
    if (!img) return false;
    NSMutableData* data = [NSMutableData data];
    CGImageDestinationRef dest = CGImageDestinationCreateWithData((__bridge CFMutableDataRef)data, (__bridge CFStringRef)UTTypePNG.identifier, 1, NULL);
    if (!dest) return false;
    CGImageDestinationAddImage(dest, img, NULL);
    bool ok = CGImageDestinationFinalize(dest);
    CFRelease(dest);
    if (!ok || data.length == 0) return false;

    uint8_t* buf = (uint8_t*)malloc(data.length);
    if (!buf) return false;
    memcpy(buf, data.bytes, data.length);
    *out_png = buf;
    *out_len = (int)data.length;
    if (out_px_w) *out_px_w = (int)CGImageGetWidth(img);
    if (out_px_h) *out_px_h = (int)CGImageGetHeight(img);
    return true;
}

bool wb_capture_window_png(uint32_t window_id, uint8_t** out_png, int* out_len, int* out_px_w, int* out_px_h, double* out_scale, char* err_buf, int err_buf_len) {
    @autoreleasepool {
        if (!wb_screen_capture_preflight()) {
            write_err(err_buf, err_buf_len, @"未授予 macOS 屏幕录制权限（Screen Recording）");
            return false;
        }
        if (@available(macOS 14.0, *)) {
            dispatch_semaphore_t sem = dispatch_semaphore_create(0);
            __block CGImageRef captured = NULL;
            __block NSError* capErr = nil;

            [SCShareableContent getShareableContentExcludingDesktopWindows:YES onScreenWindowsOnly:YES completionHandler:^(SCShareableContent* _Nullable content, NSError* _Nullable error) {
                if (error || !content) {
                    capErr = error;
                    dispatch_semaphore_signal(sem);
                    return;
                }
                SCWindow* targetWin = nil;
                for (SCWindow* w in content.windows) {
                    if (w.windowID == (CGWindowID)window_id) {
                        targetWin = w;
                        break;
                    }
                }
                if (!targetWin) {
                    capErr = [NSError errorWithDomain:@"Workbench" code:404 userInfo:@{NSLocalizedDescriptionKey: @"ScreenCaptureKit 未找到目标窗口"}];
                    dispatch_semaphore_signal(sem);
                    return;
                }
                SCContentFilter* filter = [[SCContentFilter alloc] initWithDesktopIndependentWindow:targetWin];
                SCStreamConfiguration* cfg = [[SCStreamConfiguration alloc] init];
                double scale = scale_for_rect(targetWin.frame);
                if (out_scale) *out_scale = scale;
                cfg.width = (size_t)(targetWin.frame.size.width * scale);
                cfg.height = (size_t)(targetWin.frame.size.height * scale);
                cfg.showsCursor = NO;
                [SCScreenshotManager captureImageWithFilter:filter configuration:cfg completionHandler:^(CGImageRef _Nullable image, NSError* _Nullable err2) {
                    if (image) {
                        captured = image;
                        CFRetain(captured);
                    }
                    capErr = err2;
                    dispatch_semaphore_signal(sem);
                }];
            }];
            dispatch_semaphore_wait(sem, dispatch_time(DISPATCH_TIME_NOW, 5 * NSEC_PER_SEC));
            if (captured) {
                bool ok = encode_cgimage_png(captured, out_png, out_len, out_px_w, out_px_h);
                CFRelease(captured);
                if (!ok) {
                    write_err(err_buf, err_buf_len, @"PNG 编码失败");
                }
                return ok;
            }
            if (capErr) {
                write_err(err_buf, err_buf_len, capErr.localizedDescription);
            } else {
                write_err(err_buf, err_buf_len, @"ScreenCaptureKit 截图超时");
            }
            return false;
        }
        write_err(err_buf, err_buf_len, @"需要 macOS 14+ ScreenCaptureKit 支持");
        return false;
    }
}

bool wb_cg_is_escape_pressed(void) {
    return CGEventSourceKeyState(kCGEventSourceStateHIDSystemState, (CGKeyCode)0x35);
}

char* wb_vision_ocr_png_json(const uint8_t* png_bytes, int png_len, double win_x, double win_y, double win_w, double win_h) {
    @autoreleasepool {
        if (!png_bytes || png_len <= 0 || win_w <= 0 || win_h <= 0) {
            return strdup("[]");
        }
        NSData* data = [NSData dataWithBytes:png_bytes length:(NSUInteger)png_len];
        if (!data) return strdup("[]");

        VNImageRequestHandler* handler = [[VNImageRequestHandler alloc] initWithData:data options:@{}];
        NSMutableArray* out = [NSMutableArray array];
        VNRecognizeTextRequest* req = [[VNRecognizeTextRequest alloc] initWithCompletionHandler:^(VNRequest* request, NSError* error) {
            if (error || !request.results) return;
            NSUInteger idx = 0;
            for (VNRecognizedTextObservation* obs in request.results) {
                VNRecognizedText* top = [[obs topCandidates:1] firstObject];
                if (!top || top.string.length == 0 || top.confidence < 0.35f) continue;
                CGRect bb = obs.boundingBox; // normalized bottom-left origin
                double localX = bb.origin.x * win_w;
                double localY = (1.0 - bb.origin.y - bb.size.height) * win_h;
                double w = bb.size.width * win_w;
                double h = bb.size.height * win_h;
                if (w < 2.0 || h < 2.0) continue;
                idx++;
                [out addObject:@{
                    @"id": [NSString stringWithFormat:@"ocr_%lu", (unsigned long)idx],
                    @"role": @"OCRText",
                    @"name": top.string,
                    @"enabled": @YES,
                    @"actions": @[@"CGClick"],
                    @"bounds": @{
                        @"x": @(round(win_x + localX)),
                        @"y": @(round(win_y + localY)),
                        @"width": @(round(w)),
                        @"height": @(round(h)),
                        @"localX": @(round(localX)),
                        @"localY": @(round(localY))
                    }
                }];
                if (idx >= 120) break;
            }
        }];
        req.recognitionLevel = VNRequestTextRecognitionLevelAccurate;
        req.usesLanguageCorrection = YES;
        req.recognitionLanguages = @[@"zh-Hans", @"en-US"];

        NSError* performErr = nil;
        [handler performRequests:@[req] error:&performErr];
        return dup_json_object(out);
    }
}

static volatile BOOL g_wb_app_loop_running = NO;
static NSPanel* g_wb_hud_panel = nil;
static NSTextField* g_wb_hud_label = nil;

void wb_app_run_loop(void) {
    @autoreleasepool {
        NSApplication* app = [NSApplication sharedApplication];
        [app setActivationPolicy:NSApplicationActivationPolicyAccessory];
        wb_ui_setup();
        g_wb_app_loop_running = YES;
        [app run];
        g_wb_app_loop_running = NO;
    }
}

void wb_app_stop_loop(void) {
    if (!g_wb_app_loop_running) return;
    dispatch_async(dispatch_get_main_queue(), ^{
        if (g_wb_hud_panel) {
            [g_wb_hud_panel orderOut:nil];
        }
        [NSApp stop:nil];
        NSEvent* ev = [NSEvent otherEventWithType:NSEventTypeApplicationDefined
                                         location:NSZeroPoint
                                    modifierFlags:0
                                        timestamp:0
                                     windowNumber:0
                                          context:nil
                                          subtype:0
                                            data1:0
                                            data2:0];
        if (ev) {
            [NSApp postEvent:ev atStart:YES];
        }
    });
}

void wb_hud_show(const char* status_text) {
    if (!g_wb_app_loop_running || !wb_hud_is_enabled()) return;
    NSString* msg = (status_text && status_text[0] != '\0')
        ? [NSString stringWithUTF8String:status_text]
        : @"Workbench · AI 操控中 · 按 Esc 急停";
    dispatch_async(dispatch_get_main_queue(), ^{
        @autoreleasepool {
            NSScreen* screen = [NSScreen mainScreen];
            if (!screen) return;

            if (!g_wb_hud_panel) {
                NSRect initRect = NSMakeRect(0, 0, 360, 36);
                NSPanel* panel = [[NSPanel alloc] initWithContentRect:initRect
                                                            styleMask:(NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel)
                                                              backing:NSBackingStoreBuffered
                                                                defer:NO];
                panel.level = NSStatusWindowLevel;
                panel.ignoresMouseEvents = YES;
                panel.opaque = NO;
                panel.backgroundColor = [NSColor clearColor];
                panel.hasShadow = YES;
                panel.sharingType = NSWindowSharingNone;
                panel.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces |
                                           NSWindowCollectionBehaviorFullScreenAuxiliary |
                                           NSWindowCollectionBehaviorStationary;

                NSView* pill = [[NSView alloc] initWithFrame:initRect];
                pill.wantsLayer = YES;
                pill.layer.backgroundColor = [[NSColor colorWithRed:0.06 green:0.09 blue:0.16 alpha:0.90] CGColor];
                pill.layer.cornerRadius = 18.0;
                pill.layer.borderWidth = 1.2;
                pill.layer.borderColor = [[NSColor colorWithRed:0.20 green:0.83 blue:0.60 alpha:0.75] CGColor];
                pill.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;

                NSView* dot = [[NSView alloc] initWithFrame:NSMakeRect(14, 13, 10, 10)];
                dot.wantsLayer = YES;
                dot.layer.backgroundColor = [[NSColor colorWithRed:0.20 green:0.83 blue:0.60 alpha:1.0] CGColor];
                dot.layer.cornerRadius = 5.0;
                [pill addSubview:dot];

                NSTextField* label = [NSTextField labelWithString:msg];
                label.font = [NSFont systemFontOfSize:13 weight:NSFontWeightSemibold];
                label.textColor = [NSColor whiteColor];
                label.backgroundColor = [NSColor clearColor];
                label.drawsBackground = NO;
                label.lineBreakMode = NSLineBreakByTruncatingTail;
                label.frame = NSMakeRect(32, 9, 314, 18);
                label.autoresizingMask = NSViewWidthSizable;
                [pill addSubview:label];

                panel.contentView = pill;
                g_wb_hud_panel = panel;
                g_wb_hud_label = label;
            }

            g_wb_hud_label.stringValue = msg;
            [g_wb_hud_label sizeToFit];
            CGFloat textW = g_wb_hud_label.frame.size.width;
            CGFloat pillW = fmin(fmax(textW + 50.0, 220.0), 560.0);
            CGFloat pillH = 36.0;
            g_wb_hud_label.frame = NSMakeRect(32, 9, pillW - 46.0, 18);

            NSRect vis = screen.visibleFrame;
            CGFloat x = vis.origin.x + (vis.size.width - pillW) / 2.0;
            CGFloat y = vis.origin.y + vis.size.height - pillH - 12.0;
            [g_wb_hud_panel setFrame:NSMakeRect(x, y, pillW, pillH) display:YES];
            [g_wb_hud_panel orderFrontRegardless];
        }
    });
}

void wb_hud_hide(void) {
    if (!g_wb_app_loop_running) return;
    dispatch_async(dispatch_get_main_queue(), ^{
        if (g_wb_hud_panel) {
            [g_wb_hud_panel orderOut:nil];
        }
    });
}

void wb_hud_flash_point(double screen_x, double screen_y) {
    if (!g_wb_app_loop_running || !wb_hud_is_enabled()) return;
    dispatch_async(dispatch_get_main_queue(), ^{
        @autoreleasepool {
            CGFloat mainH = CGDisplayBounds(CGMainDisplayID()).size.height;
            CGFloat size = 38.0;
            NSRect rect = NSMakeRect(screen_x - size / 2.0, (mainH - screen_y) - size / 2.0, size, size);
            NSPanel* ring = [[NSPanel alloc] initWithContentRect:rect
                                                       styleMask:(NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel)
                                                         backing:NSBackingStoreBuffered
                                                           defer:NO];
            ring.level = NSStatusWindowLevel;
            ring.ignoresMouseEvents = YES;
            ring.opaque = NO;
            ring.backgroundColor = [NSColor clearColor];
            ring.hasShadow = NO;
            ring.sharingType = NSWindowSharingNone;
            ring.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces |
                                      NSWindowCollectionBehaviorFullScreenAuxiliary |
                                      NSWindowCollectionBehaviorStationary;

            NSView* view = [[NSView alloc] initWithFrame:NSMakeRect(0, 0, size, size)];
            view.wantsLayer = YES;
            view.layer.cornerRadius = size / 2.0;
            view.layer.borderWidth = 3.0;
            view.layer.borderColor = [[NSColor colorWithRed:0.20 green:0.83 blue:0.60 alpha:0.95] CGColor];
            view.layer.backgroundColor = [[NSColor colorWithRed:0.20 green:0.83 blue:0.60 alpha:0.18] CGColor];
            ring.contentView = view;

            [ring orderFrontRegardless];
            dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(260 * NSEC_PER_MSEC)), dispatch_get_main_queue(), ^{
                [ring orderOut:nil];
            });
        }
    });
}
