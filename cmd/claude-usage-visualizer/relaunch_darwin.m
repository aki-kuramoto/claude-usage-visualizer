// Starting again through LaunchServices (see relaunch_darwin.go).

#import <Cocoa/Cocoa.h>
#include <stdlib.h>
#include <string.h>

// cuvOpenApp opens the application at path as a new instance with the
// arguments, and waits until it has finished launching (for at most 10
// seconds). It returns its
// process id, or 0 with a message in *err (to be freed).
int cuvOpenApp(const char *path, const char **args, int nargs, char **err) {
    @autoreleasepool {
        NSURL *url = [NSURL fileURLWithPath:[NSString stringWithUTF8String:path]];
        NSWorkspaceOpenConfiguration *cfg = [NSWorkspaceOpenConfiguration configuration];
        cfg.createsNewApplicationInstance = YES;
        NSMutableArray<NSString *> *a = [NSMutableArray array];
        for (int i = 0; i < nargs; i++) {
            [a addObject:[NSString stringWithUTF8String:args[i]]];
        }
        cfg.arguments = a;

        __block NSRunningApplication *app = nil;
        __block NSString *message = nil;
        dispatch_semaphore_t done = dispatch_semaphore_create(0);
        [[NSWorkspace sharedWorkspace] openApplicationAtURL:url
                                              configuration:cfg
                                          completionHandler:^(NSRunningApplication *launched, NSError *e) {
            app = launched;
            if (launched == nil) {
                message = e != nil ? e.localizedDescription : @"no application";
            }
            dispatch_semaphore_signal(done);
        }];
        if (dispatch_semaphore_wait(done, dispatch_time(DISPATCH_TIME_NOW, 10 * NSEC_PER_SEC)) != 0) {
            message = @"LaunchServices did not answer within 10 seconds";
        } else if (app != nil) {
            // NSRunningApplication updates its properties from the run
            // loop of this (the main) thread, so it has to run meanwhile.
            NSDate *end = [NSDate dateWithTimeIntervalSinceNow:10];
            while (!app.finishedLaunching && !app.terminated && [end timeIntervalSinceNow] > 0) {
                [[NSRunLoop currentRunLoop] runMode:NSDefaultRunLoopMode
                                         beforeDate:[NSDate dateWithTimeIntervalSinceNow:0.05]];
            }
            // Still launching after that (slow, but alive) is left to
            // go on, rather than having two copies.
            if (app.terminated) {
                message = @"the new copy ended at once";
            } else {
                return app.processIdentifier;
            }
        }
        *err = strdup(message.UTF8String);
        return 0;
    }
}
