# claude-usage-visualizer

<p align="center">
  <img src="assets/icon/png/icon-512.png" width="160" alt="The app icon: a round usage gauge with a troubled face, &gt;_&lt;">
</p>

> **Note:** The second half of this document is available in Japanese (日本語).

A small desktop app that shows how much of your Claude Code plan limits you have used (the five-hour limit and the weekly limits) as bars in a small window, and keeps a record of the values it reads.

- On macOS (13 or later) and Windows (10 version 1809 or later, and 11), it shows a window.
- Linux has no window yet. With `-headless`, the app only reads and records usage.

This is not an Anthropic product, and is not affiliated with or endorsed by Anthropic.

## Requirements

- Claude Code (the `claude` command), logged in with a Claude subscription. The app reads the usage through it. It looks in `PATH` and where the installers put it; on Windows, `%USERPROFILE%\.local\bin\claude.exe` (the native installer) and `%APPDATA%\npm\claude.cmd` (npm). Elsewhere, set its path in the settings. The copy of Claude Code inside Claude Desktop is not looked for: it changes place with every update, and it is not logged in on its own. If you only have Claude Desktop, install the command too, then start `claude` once and log in:

  ```powershell
  # Windows (PowerShell)
  irm https://claude.ai/install.ps1 | iex
  ```

  ```bash
  # macOS, Linux
  curl -fsSL https://claude.ai/install.sh | bash
  ```

  The app notices the new `claude` by itself within a minute; it need not be restarted.

  Version 2.1.318 or later is best. Older ones work too, but the window then warns that Claude Code is out of date, because the app may not be able to tell you that your login is about to expire (see "Claude Code before 2.1.318" below).
- To build: Go 1.24 or later. On macOS, also the Xcode command line tools. On Windows, nothing else (no C compiler).

## Install (macOS)

```bash
go run ./tools/local-install
```

This runs `go vet` and the tests, then builds `~/Applications/ClaudeUsageVisualizer.app` and signs it ad hoc. A copy that is already running keeps running until you quit it. `-q` skips vet and the tests; `-dir` installs somewhere else.

## Install (Windows)

```bash
go run ./tools/local-install
```

This runs `go vet` and the tests, then builds `claude-usage-visualizer.exe` into `%USERPROFILE%\programs\claude-usage-visualizer\`. Start it from there (or make a shortcut to it yourself; the installer makes none). A copy that is already running keeps running until you quit it; the old executable is moved aside and removed at the next install. `-q` skips vet and the tests; `-dir` installs somewhere else, for example `-dir D:\tools\cuv`.

Elsewhere, or without a window:

```bash
go run ./cmd/claude-usage-visualizer -headless
```

## The window

- One bar for each limit, with the reset time and the time left until it.
- The vertical line across a bar shows how much of the period until the reset has passed. A bar that reaches past the line means you are using more than the time elapsed would suggest.
- The thin cuts in a bar are calendar boundaries: local midnight for the weekly limits, the hour (14:00, 15:00, ...) for the five-hour limit. The small dots just below a bar divide the period into equal parts from the reset time (seven for the weekly limits, five for the five-hour limit). The period starts at the reset time, so the two kinds of ticks do not line up.
- The five-hour limit starts with the first use, so while nothing has been used Claude Code gives no reset time for it. The bar is then drawn as if the period started now: the line at the left edge, and the ticks where they would fall.
- The small triangle above a weekly bar is the time elapsed counted only by the days you use Claude; the small triangle below it is the time elapsed judged by the days still ahead. Both come from a file you can edit (see "Days" below).
- When a reading fails, the bars turn gray, and the window says what went wrong and what to do.
- The title bar is drawn by the app itself, in the style of the classic Mac OS. The box with an X on the left closes the window; the box on the right switches to the **compact view**. The box just left of it, with a line at the bottom, minimizes the window (to the Dock on macOS, to the taskbar on Windows). Drag the title bar to move the window.
- **Compact view**: like the window shade of the classic Mac OS, the window keeps its width and shrinks to its title bar, and the title shows the five-hour limit and the weekly limit for all models, such as "5h 21%  ·  week 42%". When nothing can be read, the title says only that. Switch back with the same box, a double-click on the title bar, or View > Compact View (Cmd+Shift+C on macOS, Ctrl+Shift+C on Windows).
- The menu bar inside the window (Usage, View, Settings) has Read Now, Compact View and Settings. On macOS, the same items are also in the menu bar at the top of the screen.
- Two looks: Platinum (in the style of Mac OS 8, the default) and System 7. Choose in the settings.
- On Windows, the app also has an icon in the notification area (the system tray). Its tooltip shows the same line as the compact view. Clicking it shows the window; its menu has Read Now, Settings and Quit. Closing the window leaves the app running there (see `close_action` below), and Quit in that menu ends it. Ctrl+R reads now, Ctrl+, opens the settings and Ctrl+W closes the window. The text is in Yu Gothic UI in Japanese and Segoe UI in English, drawn at each monitor's scale.
- When the app is started by another program instead of the usual way, it starts itself again the usual way, and the first process ends. Otherwise it could be ended along with that program, and it would run with that program's environment.
  - On Windows, this is when it runs in a job of another program (some terminals, editors and agents keep what they start in one) and Explorer did not start it. It asks Explorer to start it, through the shell's automation interface, as if it had been double-clicked.
  - On macOS, this is when the program inside the `.app` was run directly (not opened from the Finder, the Dock, a login item or `open`). It asks LaunchServices to open the app, as `open` does, without handing on its own environment, so that the new process has the environment of an app opened from the Finder.
  - If this cannot be done, it runs on as it is; `logs/ops-*.jsonl` has a `relaunch` line either way. It does not do so with `-headless`, or with `CUV_HIDDEN` or `CUV_SNAPSHOT_DIR`.
- Only one copy runs for each data directory (`-base`), on every OS and with `-headless` too. Starting another shows the window of the one running. When there is no window to show (that one runs with `-headless`, or in another login session), or the new one was started with `-headless`, the new one says so and ends with exit code 1.
  - The running copy keeps `instance.lock` locked. The OS lets go of the lock when the process ends, even after a crash, so the file being there does not mean that a copy runs. Don't delete it while the app is running: on macOS and Linux, a second copy could then start. Where the lock cannot be made (some network drives), the app runs without it, and `logs/ops-*.jsonl` says so.
- The text in the window can be selected with the mouse and copied (on Windows, all but the lines of each bar). Ctrl+C (Cmd+C on macOS), or Copy in the Usage menu, copies the selection, or all of the contents when nothing is selected, laid out the way a Windows message box copies itself: the title, the text and the buttons between lines of dashes.

## How the usage is read

The app keeps one `claude` process running (`claude -p --input-format stream-json --output-format stream-json ...`), sends it `/usage` at each reading, and reads the percentages from the answer.

- `/usage` is a local command that does not call a model, so reading does not use up your plan.
- Each reading still takes about three seconds of CPU in `claude`, because `/usage` also analyses your local session history. A shorter interval uses more CPU.
- Your MCP servers are not started (`--strict-mcp-config`). Your SessionStart hooks run whenever `claude` starts.
- The answer of `/usage` is not a published interface, and a Claude Code update may change it. So the app reads it in two ways and compares them:
  - `claude` attaches the limits to its answer as data (`usage_report`: for each limit what it is, the percentage as a number, the reset time as a time). The app takes the values from there when they are there. Nothing in them depends on wording.
  - `claude` leaves that data empty whenever it answers with values it remembers (see the next point), which is often. The app then reads the text (`Current session: 35% used · resets ...`). A part of a line it does not know (Claude Code 2.1.358 added `51m of 5h`) is kept in the record and otherwise passed over.
  - When both are there and say different things, when a line of the text looks like a limit but can't be read, or when a limit that was read before is no longer in the text, the window says so (see "When something can't be read"). A change the app does not understand should show up as a warning, not as a limit that quietly went missing.
  - What this can't catch: the text and the data changing at once in the same way, and values that are wrong but agree.
- `claude` remembers the usage it reads, and a long-running one can keep answering with old values: when the usage endpoint turns a reading down for coming too often (HTTP 429), `claude` does not ask it again for five minutes or more, and answers with the last values it has. After a reset of the limits, those can be values from before the reset. So the app keeps `claude`'s debug log (`--debug-file`, in `work/`) and reads in it where each answer came from. When the answer was such a remembered value, the app starts a new `claude` and asks once more (at most once every five minutes, so as not to add to the load when the endpoint really is busy). Usage > Read Now always starts a new `claude` first. Even a new `claude` answers from the values any `claude` read less than a minute ago, which right after a reset are from before it; when Read Now gets such an answer, the app reads again by itself once those values are a minute old, so the window shows the endpoint's values within about a minute. The operation log records where each answer came from (`usage_source`).

## Files

Under your home directory (`$HOME` on macOS and Linux, `%USERPROFILE%` on Windows), in `.app-data/claude-usage-visualizer/`:

| File | Content |
|---|---|
| `settings.setay` | The settings. Also editable from the settings window. |
| `days.setay` | The days (see "Days" below). |
| `logs/usage-YYYY-MM-DD.jsonl` | The usage record, one line per reading. |
| `logs/ops-YYYY-MM-DD.jsonl` | The operation log: what the app did and what happened. |
| `logs/stderr.log` | The window app's standard error, with one line per start. If the app ever crashes, the reason is written here; if it was ended from outside, nothing is. Started afresh once it passes 1 MB. |
| `work/` | The working directory where the app runs `claude`. It holds only what the app puts there: `claude`'s debug log (`claude-debug.log`, started afresh with each `claude`) and the small scripts for logging in and trusting the folder. |
| `window.json` | Windows only: where the window was, to open it there again. |
| `checks.json` | When the login expiry check and the look for a reset last worked, and since when they have failed. |
| `instance.lock` | Locked by the running copy, so that no second one runs here. Don't delete it while the app is running. |
| `webview2/` | Windows only: what the web view for claude.ai's usage page keeps, the login among it. Made when you first open the page in the app; delete it while the app is not running to log out there. |

The log files are split by UTC date. The app never deletes them.

## Settings

Change them in the settings window (Cmd+, on macOS, Ctrl+, on Windows) or in `settings.setay`, which is in the [setay](https://github.com/aki-kuramoto/setay-go) format. You may edit the file by hand; saving from the settings window rewrites only the values that changed and keeps your comments.

| Key | Default | Meaning |
|---|---|---|
| `interval_minutes` | `5` | How often usage is read, in minutes (1 to 60). |
| `claude_path` | `''` | Where the `claude` command is. Empty means find it. |
| `always_on_top` | `false` | Keep the window above the windows of other applications. |
| `language` | `'system'` | The language of the window: `'system'` (as the OS is set), `'ja'` or `'en'`. |
| `close_action` | `'ask'` | What closing the window does on macOS and Windows: `'ask'` (ask whether to quit), `'close'` (close it and keep recording; on Windows the app stays in the notification area) or `'quit'`. |
| `login_expiry_check` | `true` | Check when the login expires (see below). |
| `start_compact` | `false` | Start in the compact view. Switching while running is not written back here. |
| `theme` | `'platinum'` | The look of the window: `'platinum'` or `'system7'`. |
| `warm_up_times` | `''` | Keep the five-hour period started, with periods starting at these times of day, such as `'08:00, 13:00'` (see below). Empty is off. |

## Days

`days.setay` says how much you use Claude on each day of the week, and lists exceptions such as holidays. The triangles at the weekly bars are worked out from it. When there is none, the app writes one with weekdays weighing 9 and weekends 1. See [docs/days-setay.md](docs/days-setay.md) for how to write it; handing that document to an agent is enough to have it set up for you.

## When something can't be read

The window always says when a reading failed. A failure that lasts is also told outside the window: a "!" badge on the Dock icon (on Windows, on the icon in the notification area) and one notification. The badge goes away once it works again.

- **The usage**: when Claude Code's output can't be understood, or `claude` can't be found or started, you are told once the retry a minute later has failed too. Failures that often pass by themselves, such as a timeout, are told about once they have gone on for ten minutes and at least three readings. The time the machine sleeps does not count.
- **Only a part of the usage**: the window shows what could be read, and says in orange that a part could not be. A reset time in an unknown form is shown as Claude Code printed it, and its bar has no marks for the time. A limit that was read before and is missing now is named in the small text; after a day it is taken to be gone for good (as after a change of plan), and the warning ends.
- **The usage was read, but part of the answer could not be**: one of the two ways of reading (see "How the usage is read") failed while the other had everything. The values are complete; the window says so in orange because the next change may cost values. This is not told outside the window.
- **The login expiry check, and the look for a reset**: the window says in small text that it failed, and when it last worked. You are told outside the window once it has failed for a whole day, counted across restarts of the app.

The app can't tell you that it has stopped itself. The operation log records when an alert starts and ends (`alert`).

## When claude is not logged in

Without a login, `/usage` shows no limits. The app recognizes this (with `claude auth status`), says "Claude Code isn't logged in", puts a "!" badge on its Dock icon and shows a notification (macOS asks for permission the first time). On Windows, the badge is on the icon in the notification area, and the notification comes from that icon.

The "Log In…" button opens a terminal (on Windows, a console window) that runs `claude auth login`. The login itself happens in your browser; the app never logs in for you. Once you are logged in again, the app notices within a minute and resumes reading.

Logging in may take two attempts: in one case, the first authentication in the browser seemed to do nothing, and the second one worked.

## Login expiry check

Claude Code's login expires. The app asks `claude auth status` for the date about once an hour (and shortly after starting, and right after you log in again). From a week before the login may end, the window says how many days are left and offers the "Log In…" and "Check Again" buttons.

- A login can end up to three days before its date: `claude auth status --text` gives a range ("Sign-in ends: between 2027-01-01 and 2027-01-04"). The app counts the days to the earlier end, so the login may well last a little longer than it says.
- After you log in with the "Log In…" button, the app looks again by itself once the login has succeeded, and the warning goes away. If you logged in some other way (with `/login` in Claude Code, say), press "Check Again", or wait for the next look.
- Asking starts no conversation and uses nothing of your plan.
- When there is no date to be had, the window says so, and the operation log says why (`login_expiry`). See "When something can't be read" above.

### Claude Code before 2.1.318

Older versions do not give the date. They only say "Your login expires in 3 days · run /login to renew" right after the interactive screen starts. With such a version, the app starts the interactive `claude` on a pseudo terminal for a few seconds, about once a day, and reads whether that warning is on the screen. This is less certain, so the window warns that Claude Code is out of date for as long as it is. Update it with `claude update` in a terminal; the app starts the new version at its next reading, and the warning goes away. With the older version:

- A question that Claude Code asks first (whether to use your browser, say) hides the warning, and so does a change in its screen.
- Each look takes a few seconds of CPU, runs your SessionStart hooks, and uses a very small part of your plan: Claude Code itself sends the model one tiny request when it starts. Nothing is typed, so no conversation starts. MCP servers are not started.
- The working directory has to be trusted once (see below).

To turn it off, clear "Check when the login expires" in the settings, or write `login_expiry_check = false;` in `settings.setay`.

### Trusting the working directory once

This is only for Claude Code before 2.1.318.

When the interactive `claude` starts in a directory you have not trusted yet, it first asks whether you trust it. The app's working directory (`~/.app-data/claude-usage-visualizer/work/`) starts out untrusted, so the question comes before the warning the app is looking for.

That question is Claude Code's safety check, and your answer is written to Claude Code's settings, so the app never answers it for you. Instead, the window says the directory needs to be trusted once, with a "Trust the Folder…" button. The button opens a terminal (on Windows, a console window) that starts `claude` in the working directory: answer "Yes, I trust this folder" (the question starts on "No, exit", so press the down arrow before Enter), and leave with `/exit` once `claude` has started. The app looks again a few times over the next minutes (on Windows also as soon as the console closes), and the button goes away once the folder is trusted. The directory belongs to this app, and holds nothing but what the app puts there. If you would rather not trust it, turn the check off instead.

## The usage record

`logs/usage-YYYY-MM-DD.jsonl` has one JSON object per line, one line per reading:

```json
{"v":1,"id":"019a1b2c-...","m":"stream-json-resident","at":"2026-12-31T09:00:19+09:00","ok":true,
 "raw":{"source":"You are currently using your subscription to power your Claude Code usage",
        "limits":[{"label":"Current session","usage":"19% used","resets_at":"Dec 31 at 1pm (Asia/Tokyo)","extra":["51m of 5h"]}],
        "report":[{"kind":"session","group":"session","percent":19,"resets_at":"2026-12-31T04:00:00+00:00","scope":null}]},
 "norm":{"source":"subscription",
         "limits":[{"label":"Current session","kind":"session","group":"session","used_pct":19,"resets_at":"2026-12-31T04:00:00Z"}],
         "from":"report"},
 "error":null}
```

(Shown on several lines here; in the file, each record is one line.)

- `v`: the version of this format. `id`: a UUID v7. `m`: how the reading was taken. `at`: when, with the local offset.
- `raw`: the answer as it came. `limits` are the limit lines of the text, cut into the label, the usage, the reset time, and any other parts of the line (`extra`). `unread` (left out when empty) are lines that look like limits but could not be read. `report` (left out when `claude` attached none) is the list of limits `claude` attached as data.
- `norm`: the same values in fixed forms (percentages as numbers, reset times in UTC). `from` says where they were taken from: `report` (the data) or `text`. Keeping `raw` lets a mistake in the conversion be corrected later.
- `kind` and `group` say what a limit is: `session` (the five-hour limit, group `session`), `weekly_all` (the weekly limit for all models) and `weekly_scoped` (a weekly limit for one model), both of group `weekly`. They are as the data names them, or told from the label when the values are from the text; a kind the app does not know is kept as it came, and a label it does not know has none.
- `ok` is `true` when all of `norm` could be made and nothing speaks against it. Otherwise `error` has `stage`, `reason` and `detail`. When only a part could be read, `norm` holds that part, and a limit whose reset time could not be read has it as printed in `reset_text`. The reasons `readers_disagree` (the text and the data say different things; `norm` then has the data's values) and `limit_missing` (a limit read before is not in the text) also leave `norm` filled.
- `warning` (left out when there is none) has the same form as `error`. It is about something that could not be read while the other way of reading had everything, so `ok` stays `true`.
- The limit labels are kept as Claude Code prints them (`Current session`, `Current week (all models)`, ...). Values taken from the data get the same labels.
- Records written before this change have no `kind`, `group`, `from`, `extra` or `report`; their values are from the text.
- To find the latest values, use the last line whose `norm` is not `null` (with `ok` `true`, nothing is missing from it).

## Keeping the five-hour period started

The five-hour limit's period begins with the first use after the previous one has ended. With `warm_up_times`, the app keeps a period started, with a minimal prompt whenever none is running, and lines the periods up with the times you choose: those are the times at which you want a period to start. It is off unless you set times.

- When no period is running, the app starts one, except when that period would still be running at the next chosen time (it would end more than 15 minutes after it): then it waits for that time.
- For example, with `'07:00, 12:00, 17:00, 22:00'`, periods start at 7, 12, 17 and 22 o'clock; after the one started at 22:00 ends at 3:00, the next waits for 7:00. With `'08:00'` alone, periods follow each other from 8:00 (8, 13, 18, 23 o'clock), and the one that would cover 8:00 waits for it. If a period you started yourself ends at 13:00 with times at 7, 12, 17 and 22, the next one waits for 17:00, since one started at 13:00 would cover 17:00.
- Nothing is sent while a period is running, by the latest reading, or for five hours after a prompt of the app's own was answered. A prompt the model did not answer (the limit still reached, say) does not count as a start, and is tried again no sooner than 30 minutes later.
- The prompt goes to Haiku, with Claude Code's own system prompt replaced by one line and no tools ("Reply with 'hi' only."). One prompt used about 5,700 input tokens (mostly context Claude Code adds by itself) and 4 output tokens, about $0.0013 at list price.
- Never two prompts within 30 minutes; the attempt is saved before the prompt goes out, so a crash cannot send twice. The times are in the machine's time zone.
- If you use the same account on several machines, turn this on on one of them only: otherwise they may each send a prompt at the same moment.
- The last attempt and start are kept in `warm-up.json`; the operation log records each prompt (`warm_up`) with what it cost, and each change of decision.

## Resetting the limits (macOS and Windows)

claude.ai sometimes offers a reset of your limits. The window tells whether you have one, and has a button to use it, which presses the button on claude.ai's usage page for you.

- Not logged in: "Log In to Check for a Reset…" opens the page in a window of the app, and once you have logged in, the app looks for a reset and closes the page. The login is separate from your browser's and from `claude`'s, and is kept between starts. You log in on the site yourself; the app does not read or store your password. The title of that window shows the host you are on.
- With a reset: "Reset the Limits…" opens the site's confirmation, and the app shows you what it says. The reset is used only if you agree there, and it can't be taken back. The app never uses a reset by itself.
- Without one: the window says so, with the time it was checked, and has no button.
- Once you have opened the site in the app, the app loads the page out of sight to look for a reset: at the start, every six hours, and after you close the page. If you never open it there, the app does not go to the site. Usage > Check for a Reset… looks at once.
- The page is not a published interface. When it has changed and the app can't tell which button to press, it presses nothing, and leaves the page open for you to press it. Don't leave it to the last minute before a reset expires.
- Some ways of logging in may not work in the window: Google, for one, has announced that it does not allow its login in web views inside apps. Try another way that the site offers, such as an email.
- Anthropic's [Consumer Terms](https://www.anthropic.com/legal/consumer-terms) restrict accessing its services through automated means. Whether this button is fine under the terms that apply to you is for you to judge.
- On Windows, the page is shown by WebView2, which comes with Windows 11 and is on most Windows 10 machines. The app also needs Microsoft's `WebView2Loader.dll` next to its executable. It is not in this repository: `go run ./tools/local-install` downloads a fixed version of Microsoft's package from NuGet, checks its hash, and puts the DLL there. Without the DLL or WebView2 (as after `go build` alone, or an installation without a network), the app works without this button, and the operation log says why. The login is kept in `webview2/`.
- The operation log records each step (`reset`).

## For agents (MCP)

The same program also serves the recorded usage to agents as an MCP server, over standard input and output:

```bash
claude-usage-visualizer mcp
```

It only reads the records the running app keeps (and `days.setay`), so it answers whether or not the window is open, and says how old the values are. `-base <dir>` reads another data directory.

To use it from Claude Code, for example:

```bash
# macOS
claude mcp add -s user claude-usage -- ~/Applications/ClaudeUsageVisualizer.app/Contents/MacOS/claude-usage-visualizer mcp
```

```powershell
# Windows
claude mcp add -s user claude-usage -- "$env:USERPROFILE\programs\claude-usage-visualizer\claude-usage-visualizer.exe" mcp
```

It has one tool, `get_usage`, which returns for each limit:

- the percentage used and left, the reset time and the hours left;
- the share of the period passed: by the clock, by the days you use Claude, and judged by the days ahead (the line and the two triangles in the window);
- how the use compares with each of those, as a ratio (used ÷ elapsed) and a difference in points (used − elapsed);
- the rate that uses up exactly what is left by the reset, also per hour of the busiest kind of day;
- the actual rate over the last hour and the last three hours, and where that rate ends up by the reset: whether it runs out first, and when.

It also says whether the values may be out of date, which limit is the tightest, and the same in a few sentences. The point of these figures is that a high percentage is not by itself a reason to hold back: 90% of a weekly limit two hours before its reset can leave plenty, while 40% with three days left can be too much.

## Development

```bash
go test ./...
```

- `-base <dir>` keeps the settings and records in another directory, apart from the ones you use.
- With the environment variable `CUV_SNAPSHOT_DIR=<dir>`, the app writes PNGs of its windows as it draws them, in both the front and the background look. With `CUV_HIDDEN=1` as well, it shows no window, never comes to the front and has no Dock icon (on Windows, no icon in the notification area), so the drawing can be checked without disturbing your screen. On Windows, the drop-down lists of the settings window come out empty in these PNGs; on the screen they are filled.
- `CUV_WINDOW_AT=x,y` puts the window's top-left corner there when it is first shown (on macOS in the coordinates of System Events: from the top left of the main screen, y growing downwards; on Windows in pixels of the virtual screen).
- `CUV_RESET_URL=<url>` makes "Reset the Limits…" work on another page than claude.ai's, such as a fake one on localhost. With `CUV_RESET_ANSWER=use` (or `cancel`) as well, the app presses the button at the start and gives that answer itself, so the whole way can be checked with `CUV_HIDDEN`. With `CUV_RESET_ANSWER=check` it acts as if the button for logging in was pressed. The answer is ignored without `CUV_RESET_URL`. On Windows, what such a page keeps goes to `webview2-test/` instead, and `go test` goes the whole way with a fake page when WebView2 and the installed DLL are there (`CUV_TEST_WEBVIEW2=<dir>` names another directory with the DLL).
- `go run ./tools/genicon` draws the icon again. It is a usage gauge with a troubled face `>_<` made of terminal prompt characters; it does not use Anthropic's logo or characters. It also writes `cmd/claude-usage-visualizer/rsrc_windows_*.syso`, the Windows icon and manifest that `go build` links in. `AppIcon.icns` needs `iconutil`, which only macOS has; on other systems it is left as it is.
- On Windows, `go run ./cmd/claude-usage-visualizer` also opens a console window next to the app; the installer builds with `-ldflags=-H=windowsgui`, which does not.

## License

[MIT](LICENSE.md), except for the HTML files in `docs/reference/`. Those are copies of a page of claude.ai, made by Anthropic, and are not under the MIT License: see [docs/reference/README.md](docs/reference/README.md).

---

# claude-usage-visualizer (日本語)

<p align="center">
  <img src="assets/icon/png/icon-512.png" width="160" alt="アプリのアイコン: 困った顔 &gt;_&lt; の付いた、丸い使用量のゲージ">
</p>

Claude Code のプランの使用状況 (5 時間枠と週の枠の使用率) を小さなウィンドウにバーで表示し、読み取った値を記録し続けるアプリです。

- macOS (13 以降) と Windows (10 のバージョン 1809 以降と 11) では、ウィンドウで表示します。
- Linux では、まだウィンドウがありません。`-headless` を付けると、取得と記録だけを行います。

Anthropic の製品ではなく、Anthropic とは関係がありません。

## 必要なもの

- Claude Code (`claude` コマンド) に、Claude のサブスクリプションでログインしていること。アプリはこれを通して使用量を読みます。`PATH` と、インストーラーが置く場所から探します。Windows では `%USERPROFILE%\.local\bin\claude.exe` (公式のインストーラー) と `%APPDATA%\npm\claude.cmd` (npm) です。ほかの場所にあるときは、設定で場所を指定してください。Claude Desktop の中にある Claude Code は探しません。更新のたびに場所が変わるうえ、それ単体ではログインしていないためです。Claude Desktop しか入れていないときは、コマンドも入れて、一度 `claude` を起動してログインしてください。

  ```powershell
  # Windows (PowerShell)
  irm https://claude.ai/install.ps1 | iex
  ```

  ```bash
  # macOS、Linux
  curl -fsSL https://claude.ai/install.sh | bash
  ```

  入れた `claude` は、アプリが 1 分以内に自分で見つけます。アプリを起動し直す必要はありません。

  バージョンは 2.1.318 以降をおすすめします。それより前でも動きますが、ログインの期限が近づいても知らせられないことがあるため、Claude Code のバージョンが古いことをウィンドウで警告します (下の「2.1.318 より前の Claude Code」)。
- ビルドには Go 1.24 以降が要ります。macOS では Xcode のコマンドラインツールも要ります。Windows ではほかに何も要りません (C コンパイラーも不要です)。

## 入れ方 (macOS)

```bash
go run ./tools/local-install
```

`go vet` とテストを行ったあと、`~/Applications/ClaudeUsageVisualizer.app` を作り、アドホック署名をします。動いている古い版は、終了するまでそのまま動きます。`-q` で vet とテストを省き、`-dir` でほかの場所に入れます。

## 入れ方 (Windows)

```bash
go run ./tools/local-install
```

`go vet` とテストを行ったあと、`%USERPROFILE%\programs\claude-usage-visualizer\` に `claude-usage-visualizer.exe` を作ります。そこから起動してください (ショートカットは作らないので、必要なら自分で作ってください)。動いている古い版は、終了するまでそのまま動きます。古い exe は脇に移され、次に入れるときに消えます。`-q` で vet とテストを省き、`-dir` でほかの場所に入れます (例: `-dir D:\tools\cuv`)。

ほかの OS や、ウィンドウなしで動かすときは次のとおりです。

```bash
go run ./cmd/claude-usage-visualizer -headless
```

## 表示

- 枠ごとに、使用率のバー、リセット時刻、リセットまでの残り時間を出します。
- バーを縦に貫く線は、リセットまでの期間のうち、どれだけ時間が過ぎたかを示します。バーがこの線より右まで伸びていれば、時間の割に使いすぎです。
- バーの細い切れ目は、カレンダーの区切りです。週の枠ではローカルの日付の変わり目 (0 時)、5 時間枠では時計の正時 (14:00、15:00 など) です。バーのすぐ下の小さな点は、期間をリセットの時刻から等分した区切りです (週の枠は 7 等分、5 時間枠は 5 等分)。期間はリセットの時刻から始まるので、2 種類の区切りはずれます。
- 5 時間枠は最初に使ったときに始まるので、まだ使っていない間は Claude Code がリセット時刻を出しません。そのときは、いま始まったものとしてバーを描きます (線は左端、区切りはいま始まった場合の位置)。
- 週の枠のバーの上の小さな三角は、Claude を使う日だけで数えたときの経過です。バーの下の小さな三角は、これから先の日の重みから見た経過です。どちらも、自分で書き換えられるファイルから計算します (下の「日の設定」)。
- 取得に失敗したときは、バーを灰色にして、何が起きていて何をすればよいかを出します。
- タイトルバーは、昔の Mac OS の雰囲気でアプリ自身が描いています。左の X の箱で閉じ、右の箱で**小さく表示**に切り替えます。そのすぐ左の、下に線のある箱で、ウィンドウを最小化します (macOS では Dock に、Windows ではタスクバーに)。タイトルバーをドラッグすると移動できます。
- **小さく表示**: 昔の Mac OS のウインドウシェードのように、ウィンドウが幅はそのままでタイトルバーだけになり、タイトルに 5 時間枠と全モデルの週の枠 (「5h 21%  ·  週 42%」など) が出ます。取得できていないときは、タイトルはそのことだけを出します。同じ箱、タイトルバーのダブルクリック、「表示」→「小さく表示」(macOS は Cmd+Shift+C、Windows は Ctrl+Shift+C) で戻せます。
- ウィンドウの中のメニュー (「使用量」「表示」「設定」) には、今すぐ取得、小さく表示、設定があります。macOS では、同じものが画面上部のメニューバーにもあります。
- 見た目は、プラチナ (Mac OS 8 風、既定) と System 7 風の 2 つから設定で選べます。
- Windows では、通知領域 (タスクトレイ) にもアイコンを出します。マウスを載せると、小さく表示と同じ 1 行が出ます。クリックするとウィンドウを出し、右クリックのメニューには今すぐ取得、設定、終了があります。ウィンドウを閉じてもアプリは通知領域で動き続け (下の `close_action`)、このメニューの終了で終わります。Ctrl+R で今すぐ取得、Ctrl+, で設定、Ctrl+W でウィンドウを閉じます。文字は日本語では Yu Gothic UI、英語では Segoe UI で、モニターごとの拡大率に合わせて描きます。
- アプリが普段の形ではなく、ほかのプログラムから起動されたときは、普段の形で自分を起動し直し、最初のプロセスは終わります。そうしないと、そのプログラムと一緒に終了させられることがあり、そのプログラムの環境変数のまま動くことにもなるためです。
  - Windows では、ほかのプログラムのジョブの中で動いていて (一部のターミナル、エディター、エージェントは、起動したものをジョブにまとめます)、エクスプローラーが起動したのではないときです。シェルの自動化のインターフェースを通して、ダブルクリックと同じようにエクスプローラーに起動を頼みます。
  - macOS では、`.app` の中のプログラムが直接実行されたとき (Finder、Dock、ログイン項目、`open` から開かれたのではないとき) です。`open` と同じように、LaunchServices にアプリを開くよう頼みます。自分の環境変数は渡さないので、新しいプロセスの環境変数は Finder から開いたアプリと同じになります。
  - 起動し直せなければ、そのまま動き続けます。どちらの場合も `logs/ops-*.jsonl` に `relaunch` の行が残ります。`-headless` のときと、`CUV_HIDDEN` か `CUV_SNAPSHOT_DIR` を付けたときは、起動し直しません。
- 動くのは、データのディレクトリ (`-base`) ごとに 1 つだけです。どの OS でも、`-headless` でも同じです。もう 1 つ起動すると、動いている方のウィンドウを出します。出せるウィンドウがないとき (`-headless` で動いている、別のログインの中で動いている) と、あとから `-headless` で起動したときは、そのことを知らせて、終了コード 1 で終わります。
  - 動いているアプリは、`instance.lock` をロックし続けます。プロセスが終われば、クラッシュしたときでも OS がロックを外すので、このファイルがあっても、アプリが動いているとは限りません。アプリが動いている間は、このファイルを消さないでください。macOS と Linux では、消すと 2 つ目が起動できてしまいます。ロックできない場所 (一部のネットワークドライブなど) では、ロックなしで動き、そのことを `logs/ops-*.jsonl` に残します。
- ウィンドウの文字はマウスで選択してコピーできます (Windows では、各バーの行を除きます)。Ctrl+C (macOS では Cmd+C) か、使用量メニューのコピーで、選択した部分を、何も選択していなければ内容の全体をコピーします。全体のときは、Windows のメッセージボックスのコピーと同じく、タイトル、本文、ボタンを `-` の線で区切った形になります。

## 使用量の取り方

アプリは `claude` を 1 つ起こしっぱなしにし (`claude -p --input-format stream-json --output-format stream-json ...`)、取得のたびに `/usage` を送って、返ってきた答えから使用率を読みます。

- `/usage` はモデルを呼ばない手元のコマンドなので、取得でプランの使用量は減りません。
- ただし 1 回ごとに `claude` が CPU を約 3 秒使います。`/usage` が手元の会話の記録の分析も行うためです。取得間隔を短くすると、そのぶん CPU を使います。
- ユーザーの MCP サーバーは起動しません (`--strict-mcp-config`)。SessionStart のフックは `claude` を起動するたびに実行されます。
- `/usage` の答えは公開された形式ではなく、Claude Code の更新で変わることがあります。そこでアプリは、答えを 2 通りに読んで突き合わせます。
  - `claude` は答えに、枠をデータとしても付けています (`usage_report`: 枠ごとの種類、数値の使用率、時刻としてのリセット時刻)。これがあるときは、値をここから取ります。文の言い回しには左右されません。
  - `claude` が覚えた値で答えたとき (次の項目) は、このデータが空になります。これはよくあります。そのときは文字 (`Current session: 35% used · resets ...`) を読みます。行の中の知らない部分 (Claude Code 2.1.358 で増えた `51m of 5h` など) は、記録に残して読み飛ばします。
  - 両方あるのに食い違うとき、文字の中に枠らしいのに読めない行があるとき、前は読めていた枠が文字からなくなったときは、ウィンドウに出します (「読み取れないとき」を見てください)。アプリが知らない変わり方をしたときに、枠が黙って消えるのではなく、警告として見えるようにするためです。
  - これでも気づけないのは、文字とデータが同時に同じ向きに変わったときと、間違った値どうしが一致しているときです。
- `claude` は読んだ使用量を覚えておくので、起こしっぱなしの `claude` が古い値を答え続けることがあります。使用量の取得先が「頻度が多すぎる」と断る (HTTP 429) と、`claude` は 5 分以上取得先に聞き直さず、手元にある最後の値で答えます。枠がリセットされた直後なら、リセット前の値になります。そこでアプリは、`claude` のデバッグの記録 (`--debug-file`、`work/` に置きます) を残し、答えごとにその出どころを読み取ります。覚えた値で答えていたら、新しい `claude` を起動してもう一度聞きます (取得先が本当に混んでいるときに負荷を増やさないよう、5 分に 1 回まで)。「使用量」→「今すぐ取得」では、必ず新しい `claude` を起動してから聞きます。ただ、新しい `claude` でも、どれかの `claude` が 1 分以内に取った値があればそれで答えるので、リセットの直後はリセット前の値が返ることがあります。「今すぐ取得」の答えがそうだったときは、その値が 1 分たった頃にアプリが自動でもう一度取得するので、遅くとも 1 分ほどで取得先の値に変わります。答えの出どころは、動作の記録 (`usage_source`) に残ります。

## ファイルの置き場所

ホームディレクトリ (macOS と Linux は `$HOME`、Windows は `%USERPROFILE%`) の下の `.app-data/claude-usage-visualizer/` です。

| ファイル | 中身 |
|---|---|
| `settings.setay` | 設定。設定画面からも変えられます。 |
| `days.setay` | 日の設定 (下の「日の設定」)。 |
| `logs/usage-YYYY-MM-DD.jsonl` | 使用量の記録。1 回の取得が 1 行です。 |
| `logs/ops-YYYY-MM-DD.jsonl` | 動作の記録。アプリが何をし、何が起きたか。 |
| `logs/stderr.log` | ウィンドウ版アプリの標準エラー出力。起動ごとに 1 行入ります。アプリがクラッシュしたときは、その原因がここに書かれます。外から終了させられたときは、何も残りません。1 MB を超えたら、次の起動で空にしてから書きます。 |
| `work/` | アプリが `claude` を動かす作業フォルダー。中にあるのは、アプリが置くものだけです: `claude` のデバッグの記録 (`claude-debug.log`、`claude` を起動するたびに作り直します) と、ログインやフォルダーの信頼のための小さなスクリプト。 |
| `window.json` | Windows のみ。ウィンドウの位置。次に開くときにその位置に出します。 |
| `checks.json` | ログインの期限の確認と、リセットの確認が、最後にうまくいった時刻と、いつから失敗しているか。 |
| `instance.lock` | 動いているアプリがロックするファイル。ここで 2 つ目が動くのを防ぎます。アプリが動いている間は消さないでください。 |
| `webview2/` | Windows のみ。claude.ai の使用量ページを表示する Web ビューの保存データで、ログインも含みます。アプリの中で初めてページを開いたときに作ります。アプリを終了してから消すと、そこでのログインがなくなります。 |

記録のファイルは UTC の日付で分かれます。アプリが消すことはありません。

## 設定

設定画面 (macOS は Cmd+,、Windows は Ctrl+,) か `settings.setay` で変えられます。`settings.setay` は [setay](https://github.com/aki-kuramoto/setay-go) 形式です。手で書き換えてもよく、設定画面から保存したときは、値の変わった項目だけが書き換わります (コメントは残ります)。

| 項目 | 既定 | 意味 |
|---|---|---|
| `interval_minutes` | `5` | 使用量を取得する間隔 (分、1〜60)。 |
| `claude_path` | `''` | `claude` コマンドの場所。空なら自動で探します。 |
| `always_on_top` | `false` | ウィンドウをほかのアプリのウィンドウより常に手前に出します。 |
| `language` | `'system'` | 画面の言語。`'system'` (OS の設定に従う)、`'ja'`、`'en'`。 |
| `close_action` | `'ask'` | macOS と Windows でウィンドウを閉じたとき。`'ask'` (終了するか訊く)、`'close'` (閉じるだけで記録は続ける。Windows では通知領域に残る)、`'quit'` (終了する)。 |
| `login_expiry_check` | `true` | ログインの期限を確かめます (下の「ログインの期限の確認」)。 |
| `start_compact` | `false` | 起動した直後に小さく表示します。動いている間の切り替えは、ここには書き戻しません。 |
| `theme` | `'platinum'` | ウィンドウの見た目。`'platinum'` か `'system7'`。 |
| `warm_up_times` | `''` | 5 時間枠を始めておき、その始まりをこの時刻にそろえます。`'08:00, 13:00'` のように書きます (下の説明)。空ならオフ。 |

## 日の設定

`days.setay` には、曜日ごとにどれくらい Claude を使うかと、祝日などの例外の日を書きます。週の枠のバーの三角は、この設定から計算します。ファイルがなければ、アプリが平日の重み 9、土日の重み 1 の内容で作ります。書き方は [docs/days-setay.md](docs/days-setay.md) を見てください。エージェントに設定を頼むときも、この文書を渡せば足ります。

## 読み取れないとき

取得に失敗すると、ウィンドウにはいつもそのことが出ます。失敗が続くときは、ウィンドウの外でも知らせます。Dock のアイコン (Windows では通知領域のアイコン) に「!」を付け、通知を 1 回出します。直ると「!」は消えます。

- **使用量**: Claude Code の出力を読めないときや、`claude` が見つからない・起動できないときは、1 分後のやり直しも失敗した時点で知らせます。時間切れのように自然に直ることが多い失敗は、10 分以上、3 回以上続いたときに知らせます。マシンがスリープしていた時間は数えません。
- **使用量の一部だけ読めないとき**: 読めた分を表示し、一部を読み取れなかったことをオレンジ色で出します。知らない形のリセット時刻は、Claude Code が出した文字のまま表示し、そのバーには時間の目盛りを付けません。前は読めていたのに今は見つからない枠は、小さい文字のところに名前が出ます。1 日たつと、本当になくなった枠 (プランの変更など) として扱い、警告をやめます。
- **使用量は読めたが、答えの一部を読めないとき**: 2 通りの読み方 (「使用量の取り方」を見てください) の片方が失敗し、もう片方で全部読めたときです。値は欠けていません。次に何かが変わると値が欠けるおそれがあるので、ウィンドウにオレンジ色で出します。ウィンドウの外では知らせません。
- **ログインの期限の確認と、リセットの確認**: 失敗したことと、最後にうまくいった時刻を、ウィンドウに小さく出します。丸 1 日失敗が続くと、ウィンドウの外でも知らせます。アプリを起動し直しても、続きから数えます。

アプリ自体が止まったことは、アプリからは知らせられません。知らせ始めたときと終わったときは、操作ログに残します (`alert`)。

## ログインしていないとき

ログインしていないと、`/usage` は枠を返しません。アプリはそれを (`claude auth status` で) 見分けて「Claude Code にログインしていません」と出し、Dock のアイコンに「!」を付け、通知で知らせます (通知は macOS が初回に許可を求めます)。Windows では、通知領域のアイコンに「!」を付け、そのアイコンから通知を出します。

「ログインする…」ボタンを押すと、ターミナル (Windows ではコンソールのウィンドウ) が開いて `claude auth login` が動きます。ログインそのものはブラウザで行うもので、アプリが代わりに行うことはありません。ログインし直すと、アプリは 1 分以内に気づいて取得を再開します。

ログインは 2 回ほどやり直す必要があるかもしれません。1 回目はブラウザで認証を済ませても何も起こらず、2 回目でログインできたことがありました。

## ログインの期限の確認

Claude Code のログインには期限があります。アプリは 1 時間に 1 回ほど (起動の少しあとと、ログインし直した直後にも)、`claude auth status` で期限の日付を確かめます。ログインが切れるかもしれない日の 1 週間前から、あと何日かと、「ログインする…」と「もう一度確かめる」のボタンを出します。

- ログインは、期限の日付より最大 3 日早く切れることがあります。`claude auth status --text` も「Sign-in ends: between 2027-01-01 and 2027-01-04」のように幅で示します。アプリは早いほうの日までの日数を出すので、実際にはもう少し長く使えることもあります。
- 「ログインする…」ボタンからログインし直すと、ログインが成功したところでアプリが自分でもう一度確かめ、知らせは消えます。ほかの方法 (Claude Code の `/login` など) でログインし直したときは、「もう一度確かめる」を押すか、次の確認を待ってください。
- 確かめても会話は始まらず、プランの使用量も使いません。
- 日付が分からないときは、ウィンドウにそのことを出し、理由を操作ログに残します (`login_expiry`)。上の「読み取れないとき」も見てください。

### 2.1.318 より前の Claude Code

古い版は日付を答えません。対話画面の起動直後に「Your login expires in 3 days · run /login to renew」と知らせるだけです。そのような版では、アプリは 1 日 1 回ほど、対話モードの `claude` を疑似端末で数秒だけ起動し、画面にこの知らせが出ていないかを読みます。この方法は確実ではないので、古い版を使っている間は、Claude Code のバージョンが古いことをウィンドウで警告します。ターミナルで `claude update` を実行して更新してください。アプリは次の取得のときに `claude` を新しい版で起動し直し、警告は消えます。古い版では、次のことに気をつけてください。

- Claude Code が先に何かを質問したとき (ブラウザーを使うかどうかなど) や、画面が変わったときは、知らせを読めません。
- 1 回ごとに数秒の CPU を使い、ユーザーの SessionStart のフックが実行されます。プランの使用量もごくわずかに使います (Claude Code 自身が、起動するときにモデルにごく小さな要求を送るためです)。何も入力しないので会話は始まらず、MCP サーバーも起動しません。
- 作業フォルダーを一度だけ信頼してもらう必要があります (下を見てください)。

この確認が要らなければ、設定画面の「ログインの期限を確かめる」を外すか、`settings.setay` で `login_expiry_check = false;` にしてください。

### 作業フォルダーを一度だけ信頼してもらう理由

2.1.318 より前の Claude Code でだけ必要です。

まだ信頼していないフォルダーで対話モードの `claude` を起動すると、Claude Code はまずそのフォルダーを信頼するかを確認します。アプリの作業フォルダー (`~/.app-data/claude-usage-visualizer/work/`) も最初は信頼されていないので、この確認が先に出て、アプリが探している知らせにたどり着けません。

この確認は Claude Code の安全の仕組みで、答えは Claude Code の設定に書き込まれるので、アプリが代わりに答えることはしません。代わりにウィンドウに、作業フォルダーを一度だけ信頼する必要があることと「フォルダーを信頼する…」ボタンを出します。ボタンを押すとターミナル (Windows ではコンソールのウィンドウ) が開き、作業フォルダーで `claude` が起動します。「Yes, I trust this folder」と答え (最初は「No, exit」が選ばれているので、↓ キーで移ってから Enter を押します)、`claude` が起動したら `/exit` で終了してください。アプリはそのあと数分の間に何度か確かめ直し (Windows ではコンソールを閉じた時点でも確かめます)、信頼されていればボタンは消えます。このフォルダーはこのアプリ専用で、アプリが置くもののほかには何も入りません。信頼したくない場合は、代わりに期限の確認を外してください。

## 使用量の記録

`logs/usage-YYYY-MM-DD.jsonl` は、1 回の取得が 1 行の JSON です。

```json
{"v":1,"id":"019a1b2c-...","m":"stream-json-resident","at":"2026-12-31T09:00:19+09:00","ok":true,
 "raw":{"source":"You are currently using your subscription to power your Claude Code usage",
        "limits":[{"label":"Current session","usage":"19% used","resets_at":"Dec 31 at 1pm (Asia/Tokyo)","extra":["51m of 5h"]}],
        "report":[{"kind":"session","group":"session","percent":19,"resets_at":"2026-12-31T04:00:00+00:00","scope":null}]},
 "norm":{"source":"subscription",
         "limits":[{"label":"Current session","kind":"session","group":"session","used_pct":19,"resets_at":"2026-12-31T04:00:00Z"}],
         "from":"report"},
 "error":null}
```

(ここでは複数行に分けていますが、ファイルでは 1 件が 1 行です。)

- `v` はこの形式の版、`id` は UUID v7、`m` は取得の方法、`at` は取得した時刻 (ローカルのオフセット付き) です。
- `raw` は、返ってきた答えそのままです。`limits` は文字の中の枠の行で、名前、使用率、リセット時刻、行のそのほかの部分 (`extra`) に分けてあります。`unread` (空なら省きます) は、枠らしいのに読めなかった行です。`report` (`claude` が付けなかったときは省きます) は、`claude` がデータとして付けた枠の一覧です。
- `norm` は、同じ値を決まった形にしたもの (使用率は数、リセット時刻は UTC) です。`from` は値をどこから取ったかで、`report` (データ) か `text` (文字) です。`raw` を残すので、変換に間違いがあっても、あとで直せます。
- `kind` と `group` は、その枠が何かを表します。`session` (5 時間枠、`group` は `session`)、`weekly_all` (全モデルの週の枠)、`weekly_scoped` (モデルごとの週の枠) で、週の枠の `group` は `weekly` です。データにある呼び方のままで、値を文字から取ったときは名前から決めます。アプリが知らない種類はそのまま残し、知らない名前には付きません。
- `norm` を全部作れて、食い違いもないときは `ok` が `true` です。そうでないときは、`error` に `stage`、`reason`、`detail` が入ります。一部だけ読めたときは、`norm` にその分が入り、リセット時刻を読めなかった枠には、元の文字列が `reset_text` に入ります。`reason` が `readers_disagree` (文字とデータが食い違う。`norm` にはデータの値が入ります) と `limit_missing` (前は読めていた枠が文字にない) のときも、`norm` は入っています。
- `warning` (ないときは省きます) は `error` と同じ形です。片方の読み方では読めなかったが、もう片方で全部読めたことを表すので、`ok` は `true` のままです。
- 枠の名前は、Claude Code が出したとおり (`Current session`、`Current week (all models)` など) で持ちます。データから取った値にも同じ名前を付けます。
- この変更より前に書かれた記録には、`kind`、`group`、`from`、`extra`、`report` がありません。値は文字から取ったものです。
- 最新の値は、`norm` が `null` でない最後の行から取ってください (`ok` が `true` なら、欠けている値はありません)。

## 5 時間枠を始めておく

5 時間枠は、前の枠が終わったあとの最初の利用で始まります。`warm_up_times` を設定すると、アプリは枠が止まっていれば最小限のプロンプトを送って枠を始め、枠を始めた状態を保ちます。そのうえで、枠の始まりを決めた時刻にそろえます。設定する時刻は、「この時刻には枠が始まっていてほしい」という目印です。時刻を設定しない限りオフです。

- 枠が止まっていたら始めます。ただし、今始めると次の目印の時刻にまだその枠が続いている (目印より 15 分以上あとに終わる) ときは、始めずに目印の時刻まで待ちます。
- 例えば `'07:00, 12:00, 17:00, 22:00'` なら、7、12、17、22 時に枠が始まります。22 時に始めた枠が 3 時に終わったあとは、7 時まで待ちます。`'08:00'` だけなら、8 時から枠を続けて始め (8、13、18、23 時)、8 時をまたいでしまう枠は 8 時まで待ちます。目印が 7、12、17、22 時で、自分で使って始めた枠が 13 時に終わった場合は、13 時に始めると 17 時をまたぐので、17 時まで待ちます。
- 最新の記録で枠が動いている間と、アプリが送ったプロンプトにモデルが答えてから 5 時間は送りません。モデルが答えなかったプロンプト (まだ制限に当たっていた、など) は始まりとはみなさず、30 分以上あけてから試し直します。
- プロンプトは Haiku に送ります。Claude Code のシステムプロンプトを 1 行に置き換え、ツールもなくしています (「Reply with 'hi' only.」)。1 回で入力が約 5,700 トークン (大半は Claude Code が自分で足す文脈)、出力が 4 トークン、定価の換算で約 0.0013 ドルでした。
- 30 分以内に 2 回送ることはしません。送る前に、送ろうとしたことを保存するので、途中で落ちても二重には送りません。時刻はマシンのタイムゾーンで解釈します。
- 同じアカウントを何台かのマシンで使うときは、オンにするのは 1 台だけにしてください。両方が同じ瞬間に送ることがあります。
- 最後に試した時刻と始めた時刻は `warm-up.json` に保存します。送るたびに動作の記録 (`warm_up`) に費用と一緒に残し、判断が変わったときにもその判断を残します。

## 上限のリセット (macOS と Windows)

claude.ai では、上限のリセットを使えることがあります。ウィンドウに、使えるリセットがあるかどうかを表示し、あるときは、それを使うボタンを出します。このボタンは、claude.ai の使用量ページのボタンを代わりに押します。

- ログインしていないとき: 「ログインしてリセットを確認…」を押すと、アプリのウィンドウにページが開きます。ログインが終わると、アプリが使えるリセットを探して、ページを閉じます。このログインは、ブラウザーや `claude` のログインとは別のもので、アプリを起動し直しても残ります。ログインはサイトの上で自分で行います。アプリはパスワードを読まず、保存もしません。そのウィンドウのタイトルに、いま開いているホスト名が出ます。
- リセットがあるとき: 「上限をリセット…」を押すと、サイトの確認画面を開き、アプリがその文章を見せます。そこで同意したときだけリセットを使います。使ったリセットは元に戻せません。アプリが自分からリセットを使うことはありません。
- リセットがないとき: ないことと、確認した時刻を表示します。ボタンは出しません。
- アプリの中でサイトを一度でも開いたあとは、起動したとき、6 時間ごと、ページを閉じたあとに、画面に出さずにページを読み込んで、リセットがあるかを確認します。一度も開いていなければ、アプリはサイトに接続しません。「使用量」→「リセットを確認…」で、すぐに確認することもできます。
- このページは公開されたインターフェースではありません。ページが変わって、どのボタンを押せばよいかわからないときは、何も押さずにページを開いたままにするので、自分で押してください。リセットの期限の直前まで待たないことをおすすめします。
- ログインの方法によっては、このウィンドウで使えないことがあります。たとえば Google は、アプリの中の Web ビューでのログインを認めないと発表しています。そのときは、メールアドレスなど、サイトにあるほかの方法を試してください。
- Anthropic の[個人向けの利用規約](https://www.anthropic.com/legal/consumer-terms)は、自動化された手段でのサービスの利用を制限しています。自分に適用される規約のもとで、このボタンを使ってよいかは、自分で判断してください。
- Windows では、ページの表示に WebView2 を使います。WebView2 は Windows 11 には標準で入っていて、Windows 10 でも多くのマシンに入っています。ほかに、Microsoft の `WebView2Loader.dll` が実行ファイルの隣に必要です。これはこのリポジトリには入れていません。`go run ./tools/local-install` が、Microsoft のパッケージの決まった版を NuGet からダウンロードし、ハッシュを確かめてから置きます。DLL か WebView2 がないとき (`go build` だけでビルドしたときや、ネットワークなしでインストールしたときなど) は、このボタンなしで動き、理由を操作ログに残します。ログインは `webview2/` に保存します。
- 各段階を操作ログに記録します (`reset`)。

## エージェントから使う (MCP)

同じプログラムは、記録した使用量をエージェントに渡す MCP サーバーとしても動きます (標準入出力で話します)。

```bash
claude-usage-visualizer mcp
```

動いているアプリが残す記録 (と `days.setay`) を読むだけなので、ウィンドウを開いているかどうかに関わらず答え、値がいつのものかも返します。`-base <ディレクトリ>` で、ほかのデータの置き場所を読みます。

Claude Code から使うには、例えば次のようにします。

```bash
# macOS
claude mcp add -s user claude-usage -- ~/Applications/ClaudeUsageVisualizer.app/Contents/MacOS/claude-usage-visualizer mcp
```

```powershell
# Windows
claude mcp add -s user claude-usage -- "$env:USERPROFILE\programs\claude-usage-visualizer\claude-usage-visualizer.exe" mcp
```

道具は `get_usage` の 1 つで、枠ごとに次のものを返します。

- 使用率と残り、リセット時刻とリセットまでの時間
- 期間のうち過ぎた割合: 時計で、Claude を使う日で、これから先の日の重みで (ウィンドウの縦線と 2 つの三角)
- 使用率とそれぞれの経過の比べ: 割り算 (使用率 ÷ 経過) と、引き算 (使用率 − 経過、ポイント)
- リセットまでにちょうど使い切る 1 時間あたりの量と、いちばん使う種類の日の 1 時間あたりの量
- 最近 1 時間と 3 時間の実際の使い方の速さと、その速さのままならリセットまでにどこまで行くか (先に使い切るか、使い切るならいつか)

ほかに、値が古い可能性があるか、いちばん余裕のない枠、同じ内容を短い文にしたものも返します。これらの数字のねらいは、使用率が高いことだけを理由に作業を控えないようにすることです。週の枠の 90% でも、リセットの 2 時間前なら十分に残っていることがあり、40% でも、あと 3 日あれば使いすぎのことがあります。

## 開発

```bash
go test ./...
```

- `-base <ディレクトリ>` を付けると、設定と記録を普段のものとは別の場所に置きます。
- 環境変数 `CUV_SNAPSHOT_DIR=<ディレクトリ>` を付けると、アプリは描くたびにウィンドウを PNG で書き出します (前面と後ろの両方の見た目)。`CUV_HIDDEN=1` も付けると、ウィンドウを画面に出さず、前面にも出ず、Dock にもアイコンを出さない (Windows では通知領域にも出さない) ので、画面を乱さずに描画を確かめられます。Windows では、設定画面のドロップダウンが PNG では空になりますが、画面では入っています。
- `CUV_WINDOW_AT=x,y` で、最初にウィンドウを出す位置 (左上の角) を指定できます。macOS では座標は System Events と同じで、メインの画面の左上が原点、下向きが正です。Windows では仮想画面のピクセルです。
- `CUV_RESET_URL=<url>` を付けると、「上限をリセット…」が claude.ai ではなく、localhost の偽のページなど、別のページを相手に動きます。`CUV_RESET_ANSWER=use` (または `cancel`) も付けると、起動時にボタンを押し、確認にもその答えを自分で返すので、`CUV_HIDDEN` のままで通しで確かめられます。`CUV_RESET_ANSWER=check` なら、ログインして確認するボタンを押したときと同じ動きをします。`CUV_RESET_URL` がなければ、この答えは無視します。Windows では、そのページの保存データは `webview2-test/` に分けて置きます。また、WebView2 とインストール済みの DLL があれば、`go test` が偽のページで通しで確かめます (`CUV_TEST_WEBVIEW2=<ディレクトリ>` で、DLL のある別の場所を指定できます)。
- `go run ./tools/genicon` でアイコンを描き直せます。使用量のゲージと、ターミナルのプロンプトの文字で描いた困った顔 `>_<` で、Anthropic のロゴやキャラクターは使っていません。Windows の exe に入れるアイコンと manifest (`cmd/claude-usage-visualizer/rsrc_windows_*.syso`、`go build` が自動で取り込みます) もここで書き出します。`AppIcon.icns` には macOS にしかない `iconutil` が要るので、ほかの OS ではそのままにします。
- Windows で `go run ./cmd/claude-usage-visualizer` とすると、アプリの横にコンソールのウィンドウも開きます。インストーラーは `-ldflags=-H=windowsgui` でビルドするので開きません。

## ライセンス

[MIT](LICENSE.md) です。ただし、`docs/reference/` の HTML ファイルは対象外です。Anthropic が作った claude.ai のページの写しで、MIT ライセンスでは提供していません。[docs/reference/README.md](docs/reference/README.md) を見てください。
