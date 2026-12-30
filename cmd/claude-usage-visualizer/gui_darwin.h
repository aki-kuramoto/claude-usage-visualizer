// The C side of the macOS window. Go calls these; gui_darwin.m implements
// them with AppKit.
#ifndef CUV_GUI_DARWIN_H
#define CUV_GUI_DARWIN_H

// cuvRun starts the application on the main thread and never returns. name is
// what another copy can ask this one by to show its window.
void cuvRun(const char *name);

// cuvShowRunning asks the copy running as name, process pid, to show its
// window. It returns 1 once that copy has answered, or 0 when it has not
// within a few seconds. Call it on the main thread.
int cuvShowRunning(const char *name, int pid);

// cuvTell shows a message and returns when it is closed. Call it on the main
// thread, and not together with cuvRun.
void cuvTell(const char *title, const char *message);

// cuvUpdate hands the latest state, as JSON, to the window. It may be called
// from any thread; the string is copied before it returns.
void cuvUpdate(const char *stateJSON);

// cuvPreferredLanguages returns the OS's preferred languages, most preferred
// first, separated by newlines. The caller frees the result.
char *cuvPreferredLanguages(void);

#endif
