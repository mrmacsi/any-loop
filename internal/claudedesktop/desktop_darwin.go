//go:build darwin && cgo

package claudedesktop

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit -framework ApplicationServices
#import <AppKit/AppKit.h>
#import <ApplicationServices/ApplicationServices.h>
#include <Carbon/Carbon.h>

static id attribute(AXUIElementRef element, CFStringRef key) {
	CFTypeRef value = NULL;
	if (AXUIElementCopyAttributeValue(element, key, &value) != kAXErrorSuccess) return nil;
	return CFBridgingRelease(value);
}

static BOOL named(AXUIElementRef element, NSString *name) {
	return [name isEqual:attribute(element, kAXTitleAttribute)] ||
		[name isEqual:attribute(element, kAXDescriptionAttribute)];
}

static void find(AXUIElementRef element, NSString *role, NSString *name, NSMutableArray *results) {
	if (results.count > 1) return;
	if ([role isEqual:attribute(element, kAXRoleAttribute)]) {
		if (!name || named(element, name)) {
			[results addObject:(__bridge id)element];
			return;
		}
	}
	for (id child in attribute(element, kAXChildrenAttribute)) {
		find((__bridge AXUIElementRef)child, role, name, results);
	}
}

static NSArray *matching(AXUIElementRef element, NSString *role, NSString *name) {
	NSMutableArray *results = [NSMutableArray array];
	find(element, role, name, results);
	return results;
}

static NSString *draft(AXUIElementRef field) {
	id value = attribute(field, kAXValueAttribute);
	return [value isKindOfClass:NSString.class] ? value : nil;
}

static NSArray *sendButtons(AXUIElementRef page) {
	NSMutableArray *buttons = [NSMutableArray array];
	for (id candidate in matching(page, @"AXButton", @"Send")) {
		if ([attribute((__bridge AXUIElementRef)candidate, kAXEnabledAttribute) boolValue]) {
			[buttons addObject:candidate];
		}
	}
	return buttons;
}

static BOOL emptyDraft(NSString *value) {
	// Chromium exposes a blank contenteditable as a line break.
	return value && [value stringByTrimmingCharactersInSet:NSCharacterSet.newlineCharacterSet].length == 0;
}

static BOOL focused(AXUIElementRef app, AXUIElementRef field) {
	id current = attribute(app, kAXFocusedUIElementAttribute);
	return current && CFEqual((__bridge CFTypeRef)current, field);
}

static BOOL pastePrompt(NSRunningApplication *app, AXUIElementRef axApp, AXUIElementRef field, NSString *prompt) {
	if (!CGPreflightPostEventAccess()) return NO;
	CGEventRef down = CGEventCreateKeyboardEvent(NULL, kVK_ANSI_V, true);
	CGEventRef up = CGEventCreateKeyboardEvent(NULL, kVK_ANSI_V, false);
	if (!down || !up) {
		if (down) CFRelease(down);
		if (up) CFRelease(up);
		return NO;
	}
	CGEventSetFlags(down, kCGEventFlagMaskCommand);
	CGEventSetFlags(up, kCGEventFlagMaskCommand);
	NSPasteboard *pasteboard = NSPasteboard.generalPasteboard;
	NSInteger original = pasteboard.changeCount;
	NSMutableArray *saved = [NSMutableArray array];
	for (NSPasteboardItem *item in pasteboard.pasteboardItems) {
		NSPasteboardItem *copy = [NSPasteboardItem new];
		for (NSPasteboardType type in item.types) {
			NSData *data = [item dataForType:type];
			if (data) [copy setData:data forType:type];
		}
		if (copy.types.count) [saved addObject:copy];
	}
	BOOL posted = NO;
	if (pasteboard.changeCount == original && app.active && focused(axApp, field) && emptyDraft(draft(field))) {
		[pasteboard clearContents];
		if ([pasteboard setString:prompt forType:NSPasteboardTypeString]) {
			NSInteger temporary = pasteboard.changeCount;
			CGEventPostToPid(app.processIdentifier, down);
			CGEventPostToPid(app.processIdentifier, up);
			posted = YES;
			for (int check = 0; check < 15 && emptyDraft(draft(field)); check++) {
				[NSThread sleepForTimeInterval:0.1];
			}
			if (pasteboard.changeCount == temporary) {
				[pasteboard clearContents];
				if (saved.count) [pasteboard writeObjects:saved];
			}
		} else if (saved.count) {
			[pasteboard writeObjects:saved];
		}
	}
	CFRelease(down);
	CFRelease(up);
	return posted;
}

static const char *submitPrompt(const char *text) {
	@autoreleasepool {
		if (!AXIsProcessTrusted()) return "allow the app running tether in System Settings > Privacy & Security > Accessibility";
		NSArray *apps = [NSRunningApplication runningApplicationsWithBundleIdentifier:@"com.anthropic.claudefordesktop"];
		if (apps.count != 1) return "open one Claude Desktop instance and select the Code session";
		NSRunningApplication *app = apps.firstObject;
		id application = CFBridgingRelease(AXUIElementCreateApplication(app.processIdentifier));
		AXUIElementRef axApp = (__bridge AXUIElementRef)application;
		AXUIElementSetMessagingTimeout(axApp, 1);
		AXUIElementSetAttributeValue(axApp, CFSTR("AXManualAccessibility"), kCFBooleanTrue);
		id window = attribute(axApp, kAXFocusedWindowAttribute);
		if (!window) window = attribute(axApp, kAXMainWindowAttribute);
		if (!window || [attribute((__bridge AXUIElementRef)window, kAXMinimizedAttribute) boolValue]) {
			return "open the Claude Desktop window with the Code session";
		}
		NSArray *pages;
		for (int attempt = 0; attempt < 5; attempt++) {
			pages = matching((__bridge AXUIElementRef)window, @"AXWebArea", nil);
			if (pages.count) break;
			[NSThread sleepForTimeInterval:0.1];
		}
		AXUIElementRef page = (__bridge AXUIElementRef)pages.firstObject;
		if (pages.count != 1) return "select the Code session in Claude Desktop";
		NSString *title = attribute(page, kAXTitleAttribute);
		NSString *description = attribute(page, kAXDescriptionAttribute);
		if (![title hasSuffix:@"Claude Code"] && ![description hasSuffix:@"Claude Code"]) {
			return "select the Code session in Claude Desktop";
		}
		id sessionURL = attribute(page, kAXURLAttribute);

		NSArray *fields = matching(page, @"AXTextArea", @"Prompt");
		if (fields.count != 1) return "could not identify one Claude Code Prompt field";
		AXUIElementRef field = (__bridge AXUIElementRef)fields.firstObject;
		if (!emptyDraft(draft(field)) || sendButtons(page).count != 0) {
			return "the Claude Code composer is unreadable or has an unsent draft";
		}

		if (!app.active) {
			[app activateWithOptions:0];
			AXUIElementPerformAction((__bridge AXUIElementRef)window, kAXRaiseAction);
		}
		if (!focused(axApp, field)) AXUIElementSetAttributeValue(field, kAXFocusedAttribute, kCFBooleanTrue);
		for (int attempt = 0; attempt < 10 && (!app.active || !focused(axApp, field)); attempt++) {
			[NSThread sleepForTimeInterval:0.1];
		}
		if (!app.active || !focused(axApp, field)) return "select the Claude Code Prompt field in the unlocked desktop";

		// Pasting into the contenteditable dispatches the same edit events as user input.
		NSString *prompt = [NSString stringWithUTF8String:text];
		if (sessionURL && ![sessionURL isEqual:attribute(page, kAXURLAttribute)]) return "the Claude Code session changed";
		if (!prompt || !pastePrompt(app, axApp, field, prompt)) {
			return "could not paste into the Claude Code Prompt; check desktop access and the field";
		}

		NSCharacterSet *lineBreaks = [NSCharacterSet characterSetWithCharactersInString:@"\n"];
		for (int attempt = 0; attempt < 20; attempt++) {
			if (attempt) [NSThread sleepForTimeInterval:0.1];
			NSArray *buttons = sendButtons(page);
			if (buttons.count != 1) continue;
			AXUIElementRef button = (__bridge AXUIElementRef)buttons.firstObject;
			if (sessionURL && ![sessionURL isEqual:attribute(page, kAXURLAttribute)]) return "the Claude Code session changed";
			if (![[prompt stringByTrimmingCharactersInSet:lineBreaks]
				isEqualToString:[draft(field) stringByTrimmingCharactersInSet:lineBreaks]]) {
				return "the Claude Code Prompt did not match; review it before retrying";
			}
			if (AXUIElementPerformAction(button, kAXPressAction) != kAXErrorSuccess) return "Claude Code refused the Send action";
			for (int check = 0; check < 10; check++) {
				if (emptyDraft(draft(field))) return NULL;
				[NSThread sleepForTimeInterval:0.1];
			}
			return "Send was clicked, but Claude Code did not confirm submission; check the session before retrying";
		}
		return "the Claude Code Send button was unavailable; check the session before retrying";
	}
}
*/
import "C"

import (
	"context"
	"errors"
	"unsafe"
)

func submit(_ context.Context, prompt string) error {
	value := C.CString(prompt)
	defer C.free(unsafe.Pointer(value))
	if failure := C.submitPrompt(value); failure != nil {
		return errors.New(C.GoString(failure))
	}
	return nil
}
