// The window that shows claude.ai's usage page, and the pressing of its reset
// button for the button in the usage window.
//
// The page is the site itself, in a web view of the app's own: the user logs
// in there once, and the web view keeps the login. The app presses something
// only right after the user pressed its button, and the button that uses the
// reset only after the user has agreed to what the site's own confirmation
// says. Looking whether there is a reset presses nothing. What is pressed is
// decided in reset_page.js. Everything here runs on
// the main thread.

#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>
#include "reset_darwin.h"
#include "_cgo_export.h"

static NSString *const kUsagePage = @"https://claude.ai/settings/usage";

static const NSTimeInterval kLookInterval = 0.5;
static const NSTimeInterval kLoadTimeout = 40;  // for the page to show its usage
static const NSTimeInterval kPressTimeout = 20; // for the site to react to a press
// A page that shows no reset may still be loading it, so it has to say so for
// this long.
static const NSTimeInterval kNoneSettle = 4;
// After the login the site may pass through other pages, so it has to be away
// from the login for this long.
static const NSTimeInterval kLoginSettle = 2;
// A page that is stuck does not answer at all.
static const NSTimeInterval kAnswerTimeout = 10;
// How often to look for a reset, and how soon again when that failed.
static const NSTimeInterval kCheckInterval = 6 * 60 * 60;
static const NSTimeInterval kCheckRetry = 60 * 60;

typedef NS_ENUM(NSInteger, CUVResetPhase) {
    CUVResetIdle,
    CUVResetLoading,    // waiting for the page
    CUVResetLogin,      // the user is logging in, however long that takes
    CUVResetOpening,    // pressed the reset button; waiting for the confirmation
    CUVResetAsking,     // the user is reading the confirmation
    CUVResetConfirming, // pressed the button that uses the reset
};

@interface CUVResetPage () <WKNavigationDelegate, WKUIDelegate, NSWindowDelegate>
@property(nonatomic, strong) NSWindow *window;
@property(nonatomic, strong) WKWebView *web;
@property(nonatomic, strong) NSTextField *note;
@property(nonatomic, strong) NSMutableArray<NSWindow *> *popups;
@property(nonatomic) CUVResetPhase phase;
@property(nonatomic) CUVResetHas has;
@property(nonatomic, strong) NSDate *checkedAt;
@property(nonatomic, strong) NSDate *nextCheck; // nil: now
@property(nonatomic) BOOL use;    // the run is to use the reset, not only to look
@property(nonatomic) BOOL quiet;  // the run does not show the window
@property(nonatomic) BOOL closes; // the window goes away once the run has its answer
@property(nonatomic) BOOL committed; // the page asked for has begun to arrive
@property(nonatomic, strong) NSDate *deadline;
@property(nonatomic, strong) NSDate *noneSince;
@property(nonatomic, strong) NSDate *loggedInSince;
// run counts the presses, so that a late answer from an earlier one is
// recognized and dropped.
@property(nonatomic) NSInteger run;
@end

@implementation CUVResetPage

- (NSURL *)pageURL {
    // For development: another page, such as a saved copy.
    const char *other = getenv("CUV_RESET_URL");
    return [NSURL URLWithString:other ? [NSString stringWithUTF8String:other] : kUsagePage];
}

- (NSString *)T:(NSString *)key {
    return self.text ? self.text(key) : key;
}

- (BOOL)busy {
    return self.active && self.use && self.phase != CUVResetLogin;
}

- (BOOL)checking {
    return self.active && !self.use && self.phase != CUVResetLogin;
}

- (BOOL)active {
    return self.phase != CUVResetIdle;
}

- (void)build {
    if (self.window) {
        return;
    }
    self.popups = [NSMutableArray array];
    // The default data store is kept on disk, so the login lasts.
    WKWebViewConfiguration *config = [[WKWebViewConfiguration alloc] init];
    // Looking happens with the window closed, so the page has to run then too.
    if (@available(macOS 14.0, *)) {
        config.preferences.inactiveSchedulingPolicy = WKInactiveSchedulingPolicyNone;
    }
    self.web = [[WKWebView alloc] initWithFrame:NSMakeRect(0, 0, 1000, 700) configuration:config];
    self.web.navigationDelegate = self;
    self.web.UIDelegate = self;

    self.note = [NSTextField wrappingLabelWithString:@""];
    self.note.font = [NSFont boldSystemFontOfSize:13];

    NSWindow *w = [[NSWindow alloc] initWithContentRect:NSMakeRect(0, 0, 1000, 760)
                                              styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable |
                                                        NSWindowStyleMaskMiniaturizable | NSWindowStyleMaskResizable
                                                backing:NSBackingStoreBuffered
                                                  defer:NO];
    w.releasedWhenClosed = NO;
    w.delegate = self;
    self.window = w;
    NSView *content = w.contentView;
    for (NSView *v in @[ self.note, self.web ]) {
        v.translatesAutoresizingMaskIntoConstraints = NO;
        [content addSubview:v];
    }
    [NSLayoutConstraint activateConstraints:@[
        [self.note.topAnchor constraintEqualToAnchor:content.topAnchor constant:10],
        [self.note.leadingAnchor constraintEqualToAnchor:content.leadingAnchor constant:14],
        [self.note.trailingAnchor constraintEqualToAnchor:content.trailingAnchor constant:-14],
        [self.web.topAnchor constraintEqualToAnchor:self.note.bottomAnchor constant:10],
        [self.web.leadingAnchor constraintEqualToAnchor:content.leadingAnchor],
        [self.web.trailingAnchor constraintEqualToAnchor:content.trailingAnchor],
        [self.web.bottomAnchor constraintEqualToAnchor:content.bottomAnchor],
    ]];
    [w center];
    [self showHost:self.web];
}

// showHost puts the host of the page in the title, so that whoever types a
// password can see where it goes.
- (void)showHost:(WKWebView *)web {
    NSString *host = web.URL.host ?: @"";
    web.window.title = web.URL && ![web.URL.scheme isEqualToString:@"https"]
                           ? [NSString stringWithFormat:@"%@://%@", web.URL.scheme, host]
                           : host;
}

- (void)load {
    self.committed = NO;
    [self.web stopLoading];
    [self.web loadRequest:[NSURLRequest requestWithURL:self.pageURL]];
}

- (void)show {
    if (!self.quiet && !getenv("CUV_HIDDEN")) {
        [self.window makeKeyAndOrderFront:nil];
    }
}

- (void)open {
    [self build];
    if (!self.active) {
        self.note.stringValue = [self T:@"reset_page_note"];
        [self load];
    }
    self.quiet = NO;
    self.closes = NO;
    [self show];
}

- (void)start {
    if (self.active && !self.quiet) {
        [self show];
        return;
    }
    [self beginToUse:YES quiet:NO];
}

- (void)check {
    if (self.active) {
        if (self.quiet) {
            self.quiet = NO;
            self.closes = YES;
        }
        [self show];
        return;
    }
    // Without a reset the login works, so there is nothing to show.
    [self beginToUse:NO quiet:self.has == CUVResetHasNone];
}

- (void)checkIfDue {
    // A page the user has open is not loaded again under their hands.
    if (self.active || self.window.visible || self.nextCheck.timeIntervalSinceNow > 0) {
        return;
    }
    self.nextCheck = [NSDate dateWithTimeIntervalSinceNow:kCheckRetry];
    // Someone who has never opened the site here is not logged in, and may not
    // want the app to go there at all, so then the site is left alone. What
    // the site has kept tells. The cookie store does not: before there is a
    // web view it answers that there are no cookies.
    NSString *host = self.pageURL.host;
    [WKWebsiteDataStore.defaultDataStore
        fetchDataRecordsOfTypes:WKWebsiteDataStore.allWebsiteDataTypes
              completionHandler:^(NSArray<WKWebsiteDataRecord *> *records) {
                  if (self.active || self.window.visible) {
                      return;
                  }
                  for (WKWebsiteDataRecord *r in records) {
                      if ([host isEqualToString:r.displayName] ||
                          [host hasSuffix:[@"." stringByAppendingString:r.displayName]]) {
                          [self beginToUse:NO quiet:YES];
                          return;
                      }
                  }
                  goNoteReset("never_opened");
                  [self found:CUVResetHasLoggedOut];
                  self.onChange();
              }];
}

- (void)beginToUse:(BOOL)use quiet:(BOOL)quiet {
    [self build];
    self.run++;
    self.use = use;
    self.quiet = quiet;
    self.closes = YES;
    self.noneSince = nil;
    goNoteReset(use ? "start" : quiet ? "check" : "check_shown");
    [self enter:CUVResetLoading timeout:kLoadTimeout note:@"reset_looking"];
    [self load];
    [self show];
    [self lookLater];
}

// found keeps what a look at the page has told, and sets the next one.
- (void)found:(CUVResetHas)has {
    self.has = has;
    self.checkedAt = [NSDate date];
    self.nextCheck = has == CUVResetHasLoggedOut
                         ? NSDate.distantFuture // until the user has been at the page
                         : [NSDate dateWithTimeIntervalSinceNow:has == CUVResetHasUnsure ? kCheckRetry : kCheckInterval];
}

- (void)enter:(CUVResetPhase)phase timeout:(NSTimeInterval)timeout note:(NSString *)key {
    self.phase = phase;
    self.deadline = [NSDate dateWithTimeIntervalSinceNow:timeout];
    self.note.stringValue = [self T:key];
    self.onChange();
}

// finish ends a run, saying in the page's window how it went. result is what
// the site itself says about it, if anything.
- (void)finish:(NSString *)outcome result:(NSString *)result {
    goNoteReset((char *)outcome.UTF8String);
    NSNumber *has = @{
        @"none" : @(CUVResetHasNone),
        @"done" : @(CUVResetHasNone),
        @"ready" : @(CUVResetHasReady),
        @"pressed" : @(CUVResetHasReady), // another one is left
        @"cancelled" : @(CUVResetHasReady),
        @"login" : @(CUVResetHasLoggedOut),
    }[outcome];
    if (has) {
        [self found:has.integerValue];
    } else if ([outcome isEqualToString:@"unclear"] || self.has == CUVResetHasUnknown || (!self.use && !self.quiet)) {
        [self found:CUVResetHasUnsure];
    } else {
        // A look that failed does not take back what an earlier one told.
        self.nextCheck = [NSDate dateWithTimeIntervalSinceNow:kCheckRetry];
    }
    [self enter:CUVResetIdle timeout:0 note:[@"reset_" stringByAppendingString:outcome]];
    if (result.length > 0) {
        self.note.stringValue = [NSString stringWithFormat:@"%@ (%@)", self.note.stringValue, result];
    }
    // Then there is nothing to do on the page, and the usage window tells.
    BOOL told = [outcome isEqualToString:@"none"] || [outcome isEqualToString:@"ready"];
    if (told && self.closes && !self.quiet && self.sees()) {
        [self.window orderOut:nil];
        return;
    }
    [self show];
}

- (void)lookLater {
    NSInteger run = self.run;
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(kLookInterval * NSEC_PER_SEC)), dispatch_get_main_queue(), ^{
        if (run == self.run && self.active && self.phase != CUVResetAsking) {
            [self look];
        }
    });
}

// ask runs reset_page.js in the page, in a world of its own that the page's
// scripts cannot reach, and only on the usage page's own site. The answer is
// nil when it could not be run.
- (void)ask:(NSString *)action then:(void (^)(NSDictionary *))then {
    NSURL *now = self.web.URL, *page = self.pageURL;
    if (!self.committed || ![now.scheme isEqualToString:page.scheme] ||
        !(now.host == page.host || [now.host isEqualToString:page.host])) {
        then(nil);
        return;
    }
    static NSString *script;
    if (!script) {
        char *s = goResetScript();
        script = [NSString stringWithUTF8String:s];
        free(s);
    }
    NSInteger run = self.run;
    __block BOOL answered = NO;
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(kAnswerTimeout * NSEC_PER_SEC)), dispatch_get_main_queue(), ^{
        if (!answered && run == self.run) {
            answered = YES;
            then(nil);
        }
    });
    [self.web evaluateJavaScript:[NSString stringWithFormat:@"(%@\n)('%@')", script, action]
                         inFrame:nil
                  inContentWorld:WKContentWorld.defaultClientWorld
               completionHandler:^(id value, NSError *error) {
                   if (answered || run != self.run) {
                       return;
                   }
                   answered = YES;
                   NSData *data = [value isKindOfClass:[NSString class]] ? [value dataUsingEncoding:NSUTF8StringEncoding] : nil;
                   id answer = data ? [NSJSONSerialization JSONObjectWithData:data options:0 error:nil] : nil;
                   then([answer isKindOfClass:[NSDictionary class]] ? answer : nil);
               }];
}

- (void)look {
    [self ask:@"look" then:^(NSDictionary *a) {
        [self take:a];
    }];
}

// take decides the next step from what the page shows.
- (void)take:(NSDictionary *)a {
    NSString *state = a[@"state"] ?: @"loading";
    // More than one is a matter for the pressing only.
    if (!self.use && [state isEqualToString:@"several"]) {
        state = @"ready";
    }
    // Once the reset may have been used, only what the page shows can end the
    // wait; the end of the time to wait says that it is unclear.
    if (self.phase != CUVResetConfirming &&
        ([state isEqualToString:@"unknown"] || [state isEqualToString:@"several"])) {
        [self finish:@"by_hand" result:nil];
        return;
    }
    switch (self.phase) {
    case CUVResetLoading:
        if ([state isEqualToString:@"login"]) {
            if (self.quiet) {
                [self finish:@"login" result:nil];
                return;
            }
            goNoteReset("login");
            [self found:CUVResetHasLoggedOut];
            self.loggedInSince = nil;
            [self enter:CUVResetLogin timeout:0 note:@"reset_login"];
            [self show];
            [self lookLater];
            return;
        }
        if ([state isEqualToString:@"ready"] && !self.use) {
            [self finish:@"ready" result:nil];
            return;
        }
        if ([state isEqualToString:@"ready"]) {
            [self enter:CUVResetOpening timeout:kPressTimeout note:@"reset_looking"];
            [self ask:@"open" then:^(NSDictionary *b) {
                if (![b[@"pressed"] boolValue]) {
                    [self finish:@"by_hand" result:nil];
                    return;
                }
                [self lookLater];
            }];
            return;
        }
        if ([state isEqualToString:@"empty"]) {
            [self finish:@"none" result:nil];
            return;
        }
        if ([state isEqualToString:@"none"]) {
            self.noneSince = self.noneSince ?: [NSDate date];
            if (-self.noneSince.timeIntervalSinceNow >= kNoneSettle) {
                [self finish:@"none" result:nil];
                return;
            }
        } else {
            self.noneSince = nil;
        }
        break;
    case CUVResetLogin:
        [self takeLogin:a];
        [self lookLater];
        return;
    case CUVResetOpening:
        if ([state isEqualToString:@"confirm"]) {
            [self askUser:a];
            return;
        }
        break;
    case CUVResetConfirming:
        // The reset is gone, so it was used. Otherwise the site's notice
        // tells, as when there is another reset left. The button alone says
        // nothing: it may stay until the site has answered.
        if ([state isEqualToString:@"empty"] || [a[@"result"] length] > 0) {
            [self finish:[state isEqualToString:@"empty"] ? @"done" : @"pressed" result:a[@"result"]];
            goFetchNow();
            return;
        }
        break;
    default:
        return;
    }
    if (self.deadline.timeIntervalSinceNow <= 0) {
        // After the reset may have been used, never suggest pressing again
        // without looking.
        BOOL confirmed = self.phase == CUVResetConfirming;
        [self finish:confirmed ? @"unclear" : self.phase == CUVResetLoading ? @"not_shown" : @"by_hand" result:nil];
        if (confirmed) {
            goFetchNow();
        }
        return;
    }
    [self lookLater];
}

// takeLogin goes on with the press once the user has logged in. The answer is
// nil while the login is on another site or between two pages.
- (void)takeLogin:(NSDictionary *)a {
    NSString *state = a[@"state"];
    if (!state || [state isEqualToString:@"login"]) {
        self.loggedInSince = nil;
        return;
    }
    self.loggedInSince = self.loggedInSince ?: [NSDate date];
    if (-self.loggedInSince.timeIntervalSinceNow < kLoginSettle) {
        return;
    }
    goNoteReset("logged_in");
    [self enter:CUVResetLoading timeout:kLoadTimeout note:@"reset_looking"];
    self.noneSince = nil;
    // The site may lead to another page than the usage after the login.
    if ([state isEqualToString:@"loading"]) {
        [self load];
    }
}

// askUser shows what the site's confirmation says, and presses the button the
// user chooses. The reset cannot be taken back, so Return is on Cancel.
- (void)askUser:(NSDictionary *)site {
    [self enter:CUVResetAsking timeout:0 note:@"reset_asking"];
    goNoteReset("asking");
    NSAlert *alert = [[NSAlert alloc] init];
    alert.messageText = site[@"title"] ?: @"";
    alert.informativeText = [NSString stringWithFormat:@"%@\n\n%@", site[@"message"] ?: @"", [self T:@"reset_from_site"]];
    NSButton *use = [alert addButtonWithTitle:site[@"use"] ?: @""];
    use.keyEquivalent = @"";
    NSButton *cancel = [alert addButtonWithTitle:site[@"cancel"] ?: @""];
    cancel.keyEquivalent = @"\r";
    [self.window deminiaturize:nil];
    [self show];
    void (^answered)(NSModalResponse) = ^(NSModalResponse r) {
        [self answer:r == NSAlertFirstButtonReturn site:site];
    };
    // For development, with another page only: answer without a window.
    const char *test = getenv("CUV_RESET_ANSWER");
    if (test && getenv("CUV_RESET_URL")) {
        answered(strcmp(test, "use") == 0 ? NSAlertFirstButtonReturn : NSAlertSecondButtonReturn);
        return;
    }
    [alert beginSheetModalForWindow:self.window completionHandler:answered];
}

- (void)answer:(BOOL)use site:(NSDictionary *)site {
    if (!use) {
        [self ask:@"cancel" then:^(NSDictionary *a) {
            [self finish:@"cancelled" result:nil];
        }];
        return;
    }
    // What is pressed has to be what the user read.
    [self ask:@"look" then:^(NSDictionary *a) {
        if (![a[@"state"] isEqual:@"confirm"] || ![a[@"title"] isEqual:site[@"title"]] ||
            ![a[@"use"] isEqual:site[@"use"]]) {
            [self finish:@"by_hand" result:nil];
            return;
        }
        [self enter:CUVResetConfirming timeout:kPressTimeout note:@"reset_confirming"];
        [self ask:@"confirm" then:^(NSDictionary *b) {
            if (b && ![b[@"pressed"] boolValue]) {
                [self finish:@"by_hand" result:nil];
                return;
            }
            goNoteReset("confirmed");
            [self lookLater];
        }];
    }];
}

// --- the web view -------------------------------------------------------------

- (void)webView:(WKWebView *)web didCommitNavigation:(WKNavigation *)n {
    if (web == self.web) {
        self.committed = YES;
    }
    [self showHost:web];
}

- (void)webView:(WKWebView *)web didFinishNavigation:(WKNavigation *)n {
    [self showHost:web];
}

- (void)webView:(WKWebView *)web didFailProvisionalNavigation:(WKNavigation *)n withError:(NSError *)error {
    BOOL replaced = [error.domain isEqualToString:NSURLErrorDomain] && error.code == NSURLErrorCancelled;
    if (web != self.web || replaced) {
        return;
    }
    if (self.phase == CUVResetLoading) {
        [self finish:@"load_failed" result:error.localizedDescription];
    } else if (!self.active) {
        self.note.stringValue = [NSString stringWithFormat:@"%@ (%@)", [self T:@"reset_load_failed"], error.localizedDescription];
    }
}

// A login may open a window of its own (to sign in with another account).
- (WKWebView *)webView:(WKWebView *)web
    createWebViewWithConfiguration:(WKWebViewConfiguration *)config
               forNavigationAction:(WKNavigationAction *)action
                    windowFeatures:(WKWindowFeatures *)features {
    WKWebView *view = [[WKWebView alloc] initWithFrame:NSMakeRect(0, 0, 520, 640) configuration:config];
    view.navigationDelegate = self;
    view.UIDelegate = self;
    NSWindow *w = [[NSWindow alloc] initWithContentRect:view.frame
                                              styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskResizable
                                                backing:NSBackingStoreBuffered
                                                  defer:NO];
    w.releasedWhenClosed = NO;
    w.delegate = self;
    w.contentView = view;
    [w center];
    [self.popups addObject:w];
    if (!getenv("CUV_HIDDEN")) {
        [w makeKeyAndOrderFront:nil];
    }
    return view;
}

- (void)webViewDidClose:(WKWebView *)web {
    if (web != self.web) {
        [web.window close];
    }
}

- (void)windowWillClose:(NSNotification *)n {
    if (n.object == self.window) {
        if (self.phase == CUVResetLogin) {
            // Closing the page instead of logging in gives up.
            self.run++;
            goNoteReset("login_closed");
            [self enter:CUVResetIdle timeout:0 note:@"reset_page_note"];
        } else if (self.checking) {
            self.quiet = YES; // goes on out of sight
        } else if (!self.active) {
            // The user may have logged in or used a reset on the page.
            self.nextCheck = nil;
            dispatch_async(dispatch_get_main_queue(), ^{
                [self checkIfDue];
            });
        }
    }
    [self.popups removeObject:n.object];
}

@end
