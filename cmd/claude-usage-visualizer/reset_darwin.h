// The window with claude.ai's usage page (see reset_darwin.m).
#ifndef CUV_RESET_DARWIN_H
#define CUV_RESET_DARWIN_H

#import <Foundation/Foundation.h>

// CUVResetHas is what is known about a reset of the limits.
typedef NS_ENUM(NSInteger, CUVResetHas) {
    CUVResetHasUnknown,   // not looked yet
    CUVResetHasLoggedOut, // only a login can tell
    CUVResetHasNone,
    CUVResetHasReady,
    CUVResetHasUnsure, // looked, but could not tell
};

@interface CUVResetPage : NSObject
// text looks a string up in the language of the window.
@property(nonatomic, copy) NSString * (^text)(NSString *key);
// onChange is called when any of the properties below may have changed.
@property(nonatomic, copy) void (^onChange)(void);
// sees answers whether the user can see in the usage window what is known.
@property(nonatomic, copy) BOOL (^sees)(void);
@property(nonatomic, readonly) CUVResetHas has;
// checkedAt is when has was found out.
@property(nonatomic, readonly) NSDate *checkedAt;
// checking is whether the page is being looked at, without pressing anything.
@property(nonatomic, readonly) BOOL checking;
// busy is whether a reset is being used, other than waiting for the user to
// log in.
@property(nonatomic, readonly) BOOL busy;
// open shows the page, to look at it.
- (void)open;
// checkIfDue looks for a reset, out of sight, when it is time to.
- (void)checkIfDue;
// check looks for a reset because the user asked, showing the page when a
// login may be needed.
- (void)check;
// start loads the page and presses its reset button, asking the user before
// the reset is used.
- (void)start;
@end

#endif
