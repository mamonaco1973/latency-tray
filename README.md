# latency-tray

A small, portable Windows tray app that sends an HTTP(S) GET to one URL on a
schedule, records how long each part of the request took and whether it
succeeded, and shows the result as a colored tray icon and a local graph page.

It is meant for end users on laptops whose network you do not control. Each
probe is split into DNS, TCP connect, TLS handshake and time to first byte,
so you can tell "my network is slow" (DNS / connect / TLS grow) from "the
server is slow" (time to first byte grows).

- One `.exe`, no installer, no admin rights, no service, no driver.
- Runs from any user-writable folder, such as `Downloads\`.
- Pure Go (`CGO_ENABLED=0`), cross-compiled from Linux for Windows amd64 and arm64.

## What it does on the network

| Traffic | When | Notes |
|---|---|---|
| `GET <url>` | every `-interval`, on **Probe now**, and on resume | Only the configured URL. Redirects are **not** followed (a 3xx counts as a failure). Headers: `User-Agent: latency-tray/<version>`, `Cache-Control: no-cache`. The body is read (up to 1 MiB) and thrown away. |
| DNS lookup for the URL host (or proxy host) | with each probe | Through the normal Windows resolver. |
| Proxy auto-config (PAC / WPAD) | at most every 5 minutes | Only if Windows is set to use a PAC script or auto-detect. Windows (WinHTTP) fetches and runs the PAC file, the same way the browser does. |
| Local graph server | while the app runs | Listens on `127.0.0.1` only, random port. Never on another interface. |
| Graph window (WebView2) | while the graph window is open | Loads only the local page. WebView2 is Microsoft's Edge runtime and follows your Edge / WebView2 policies; latency-tray starts it with SmartScreen and background networking turned off. Use `-graph browser` to avoid WebView2 entirely. |

It sends **nothing else**: no telemetry, no update checks, no crash reports,
no fonts or scripts from a CDN. The graph page's HTML, CSS, JavaScript and the
chart library are compiled into the exe (`go:embed`), and the page's
Content-Security-Policy only allows its own origin.

**TLS** uses the Windows certificate store (Go's default on Windows calls the
Windows chain verifier), so enterprise TLS-inspection roots that Windows
trusts work. There is no option to turn verification off. TLS 1.2 is the
minimum.

**"Up"** means a 2xx response within `-timeout`.

### The graph window

**Show graph** opens the graph in its own window, using the Microsoft Edge
WebView2 runtime that ships with Windows 11 (and most up-to-date Windows 10).
If WebView2 is missing or fails, it opens the same page in the default browser
instead. `-graph browser` always uses the browser.

The window runs in a separate process: the same exe, started by the tray as
`latency-tray.exe -graph-window <id>`. A WebView2 problem therefore can't stop
monitoring. The tray hands the page address to that process on stdin (not on
the command line), the process only accepts a `http://127.0.0.1:` address,
and it closes when the tray quits. Developer tools, context menus, autofill
and password saving are turned off in the window.

The WebView2 runtime is found the documented way (its registry keys) and
Microsoft's signed `EmbeddedBrowserWebView.dll` is loaded from the runtime's
install folder with `LoadLibrary`. No DLL is bundled inside latency-tray.exe
and nothing is loaded from memory.

### The local graph page

The page is served at `http://127.0.0.1:<random port>/<token>/`. `<token>` is 32 random bytes made at each start, compared in
constant time. Without it every path returns 404, so other local processes
and users cannot read the data. Requests whose `Host` header is not exactly
`127.0.0.1:<port>` are refused, which blocks DNS-rebinding attacks from web
pages. The server only answers `GET` and `HEAD`, and only for five fixed
files plus `api/data`.

The page has:

- a range picker (1h / 24h / 7d; the range is also kept in the URL as `#24h`)
- total latency over time, with failed probes as red lines and the `-warn-ms` threshold as a dashed line
- latency split into stacked phases (DNS, TCP, TLS, TTFB)
- uptime % and p50 / p95 / max for the range
- a table of the newest 50 failures with their error class
- **Copy summary**, which copies plain text for a support ticket

## Tray icon

| Color | Meaning |
|---|---|
| Green | last probe up and under `-warn-ms` |
| Amber | last probe slow (`>= -warn-ms`), or any failure in the last 5 minutes |
| Red | `-fail-threshold` failures in a row |
| Grey | paused, or no probe yet |

The tooltip shows the URL host, the last total time (or the last error class)
and uptime % over the last hour.

Menu: **Show graph · Pause / Resume · Probe now · Open data folder · Start at login · Quit**.

The icons are drawn in code (anti-aliased circles encoded as `.ico`); the exe
needs no other files. The `systray` library writes the current icon to a
small file in `%TEMP%` because Windows loads tray icons from files.

## Usage

```
latency-tray-windows-amd64.exe -url https://app.example.com/health
```

| Flag | Default | Meaning |
|---|---|---|
| `-url` | (required) | URL to GET. Must be `http://` or `https://`. |
| `-interval` | `30s` | Time between probes (Go duration: `15s`, `1m`, ...). Minimum `1s`. |
| `-timeout` | `10s` | Time limit for one probe, including reading the body. |
| `-warn-ms` | `500` | A successful probe at or above this total time is "slow" (amber). |
| `-fail-threshold` | `3` | Failures in a row before the icon turns red. |
| `-fresh` | `true` | `true`: no keep-alive, so every probe pays DNS + TCP + TLS (measures network + server). `false`: reuse the connection, so after the first probe mostly the server time is measured. Use `-fresh=false` to set it. |
| `-retention-days` | `14` | Delete history files older than this many days. `0` keeps everything. |
| `-graph` | `window` | `window`: show the graph in its own WebView2 window, falling back to the browser. `browser`: always use the default browser. |
| `-version` | | Show the version and exit. |

Because the exe is a GUI program it has no console: errors and `-h` output are
shown in a message box.

### config.json

Settings can also go in `%APPDATA%\latency-tray\config.json`. **Values in the
file override the flags**, so an administrator can change settings without
touching shortcuts or the start-at-login entry. Keys are the flag names;
unknown keys are an error.

```json
{
  "url": "https://app.example.com/health",
  "interval": "30s",
  "timeout": "10s",
  "warn-ms": 500,
  "fail-threshold": 3,
  "fresh": true,
  "retention-days": 14,
  "graph": "window"
}
```

The effective settings are written to the log at start-up.

### One instance per URL

A named mutex (`Local\latency-tray-<id>`, where `<id>` is a hash of the URL)
stops a second copy for the same URL; the second copy shows "already running"
and exits. Different URLs can run side by side and share the data folder.

### Start at login

The menu toggle writes or deletes a value under
`HKCU\Software\Microsoft\Windows\CurrentVersion\Run` named
`latency-tray-<id>`, holding the exe's current path and arguments. Nothing
needs admin rights. If you move the exe, toggle it off and on again.

## Data locations

| What | Where |
|---|---|
| Settings (optional) | `%APPDATA%\latency-tray\config.json` |
| History | `%LOCALAPPDATA%\latency-tray\history-YYYY-MM-DD.jsonl` (UTC days, one JSON object per probe) |
| Log | `%LOCALAPPDATA%\latency-tray\latency-tray.log`, rotated at 1 MiB to `latency-tray.log.1` |
| Start at login | `HKCU\Software\Microsoft\Windows\CurrentVersion\Run\latency-tray-<id>` |
| Tray icon cache | `%TEMP%\systray_temp_icon_*` (written by the tray library) |
| Graph window profile | `%LOCALAPPDATA%\latency-tray\WebView2\` (WebView2 cache and settings; only made if the window is used) |

Each history line looks like:

```json
{"t":"2026-12-16T13:00:00.123Z","url":"https://app.example.com/health","dns_ms":3.1,"connect_ms":18.4,"tls_ms":41.0,"ttfb_ms":95.2,"total_ms":158.9,"status":200,"up":true,"remote_ip":"203.0.113.10"}
```

Failures add `err_class` (`dns`, `connect`, `tls`, `timeout`, `http-status`,
`proxy-auth-407`, `other`) and `err_msg`. When a proxy is used, `proxy` holds
`scheme://host:port` (credentials are never stored) and `remote_ip` is the
proxy's address.

The log holds only app events (start, exit, pause, status changes, settings,
errors) and one line per probe result. It never holds the graph token or any
response content.

To remove the app: turn off **Start at login** (or delete the Run value), quit,
delete the exe and the two folders above.

## Proxies

The proxy is chosen per probe, the way Windows would:

1. If Windows uses a PAC script or auto-detect (WPAD), the PAC result is used.
2. Otherwise, if a static proxy is set in Windows settings, it is used (with its bypass list).
3. Otherwise `HTTPS_PROXY` / `HTTP_PROXY` / `NO_PROXY` from the environment.
4. Otherwise a direct connection.

The settings are re-read every 5 minutes, so a laptop that changes networks
picks up the new proxy without a restart.

### Known limitation: proxies that need Windows login (407)

latency-tray does **not** do NTLM, Kerberos or Basic proxy authentication.
If the proxy answers `407 Proxy Authentication Required` (for HTTPS, on the
`CONNECT`), the probe fails with error class **`proxy-auth-407`**, separate
from all other failures, so you can measure how often this happens in the
field. To probe through such a proxy, add the URL to the proxy's
unauthenticated allowlist, or add the host to the bypass list.

## Releases

Pushing a `v*` tag runs `.github/workflows/release.yml`. It lints, tests and
builds both exes, then publishes a GitHub release with the exes and a
`SHA256SUMS` file. The version in the exe is the tag without the `v`.

```bash
git tag -a v0.1.0 -m "v0.1.0" && git push origin v0.1.0
```

## Building from Linux

Needs Go 1.26 or later and `make`. No C compiler.

```sh
make lint        # gofmt check + go vet for Linux, windows/amd64, windows/arm64
make test        # unit tests (CGO_ENABLED=0)
make build       # dist/latency-tray-windows-amd64.exe and -arm64.exe
make all         # all three
```

`make build` first runs `go tool go-winres` to make `rsrc_windows_*.syso`
(icon, version info, and a manifest with `asInvoker`, per-monitor DPI and
long paths), which `go build` links in. Builds use
`-trimpath -ldflags "-H windowsgui -X main.version=$(VERSION)"`. Set
`VERSION=0.1.1` to change the version.

`make icon` regenerates `cmd/latency-tray/winres/icon.png` from the tray icon
code.

### Layout

```
cmd/latency-tray/      main: flags, wiring; winres/ holds resource definitions
internal/probe/        one timed GET (httptrace), error classes, system proxy
internal/history/      JSONL files per day: append, range read, retention
internal/stats/        uptime, percentiles, tray status, ticket summary
internal/monitor/      probe loop, pause / probe-now, in-memory last hour
internal/web/          127.0.0.1 graph server; assets/ is embedded
internal/tray/         tray icon, tooltip and menu; icon drawing
internal/graphwin/     WebView2 graph window (child process) and browser fallback
internal/winutil/      mutex, HKCU Run value, shell open, message box
internal/config/       flags + config.json
internal/applog/       size-rotated log file
tools/genicon/         writes the exe icon PNG
```

## Allowlisting

v0.1 is **unsigned**. Until it is signed, allowlist it by file hash (SHA-256
of the exact exe you ship; it changes with every build) or by path.

Once signed (see `make sign-stub` for the intended `osslsigncode` / `jsign`
commands), use a **publisher rule** instead, so new versions need no new rule:

- **AppLocker / WDAC**: publisher rule on the signing certificate, product
  name `latency-tray`, file name `latency-tray-windows-*.exe`, version
  `0.1.0.0` and above. Because it runs from user-writable folders, the
  default AppLocker path rules will not allow it; the publisher rule will.
- **Defender for Endpoint / other EDR**: certificate indicator (allow) for the
  signing certificate.
- **Proxy / firewall**: the app only needs outbound access to the probed URL
  (and the PAC host, if PAC is used). It accepts connections only from
  `127.0.0.1`, so no inbound firewall rule is needed and Windows Firewall
  should not prompt.

Version info in the exe: ProductName `latency-tray`, OriginalFilename
`latency-tray.exe`, FileVersion `0.1.0.0`.

## Dependencies

Kept to the minimum, pinned in `go.mod` / `go.sum`.

| Module | Version | In the exe? | Why |
|---|---|---|---|
| `fyne.io/systray` | v1.12.2 | yes | Tray icon and menu in pure Go on Windows (no cgo). On Windows it also links `github.com/godbus/dbus/v5` (used only on Linux; never connects on Windows). |
| `github.com/mattn/go-ieproxy` | v0.0.12 | yes | Reads the Windows user proxy settings and evaluates PAC / WPAD through WinHTTP. |
| `golang.org/x/net` | v0.65.0 | yes | `http/httpproxy` for the static proxy bypass list. Already required by go-ieproxy; raised to the current release. |
| `golang.org/x/sys` | v0.51.0 | yes | Windows mutex, registry, `ShellExecute`, `MessageBox`. Already required by systray and go-ieproxy; raised to the current release. |
| `golang.org/x/text` | v0.45.0 | yes (indirect) | Pulled in by `x/net`. |
| `github.com/wailsapp/go-webview2` | v1.0.23 | yes | The graph window. Chosen over `jchv/go-webview2` because that one embeds `WebView2Loader.dll` and loads it from memory; this one finds the installed runtime in pure Go and uses `LoadLibrary`. Its `go.mod` lists `jchv/go-winloader`, which is only compiled with the `native_webview2loader` build tag; latency-tray never sets it, so it is not in the exe. |
| `github.com/tc-hib/go-winres` | v0.3.3 | **no** (build tool) | Writes the icon, version info and manifest `.syso`. Declared with `tool` in `go.mod`; its own dependencies (urfave/cli, x/image, nfnt/resize, ...) are build-time only. |
| uPlot | 1.6.32 (MIT) | yes (embedded JS) | Time-series chart, ~50 KB. Vendored in `internal/web/assets/vendor/uplot/` with source URL and hashes in `VENDOR.md`. |

List exactly what is linked into the Windows exe with:

```sh
GOOS=windows go list -deps ./cmd/latency-tray | grep '\.' | sort
```

## Tests

`make test` runs:

- **probe**: against `httptest` servers that are slowed down, time out, return
  5xx / 3xx / 404, refuse connections, present an untrusted certificate,
  fail DNS; a 407 proxy (plain and `CONNECT`); and a real `CONNECT` proxy to
  show probes go through it. Also the error classifier on its own.
- **history**: append, range reads across day files, other URLs filtered,
  torn lines skipped, retention.
- **stats**: percentiles, uptime, every status threshold, summary text.
- **monitor**: status changes, history survives a restart, pause / resume.
- **web**: loopback bind, token required, wrong `Host` refused, no directory
  listing, `api/data` for each range.
- **config**, **tray** (icon format, tooltip), **applog** (rotation).
- **graphwin**: the window only accepts a loopback page address; browser mode
  and the fallback when the window can't start. (The WebView2 window itself
  needs Windows and is not covered by unit tests.)

## Not in v0.1

- **Code signing**: `make sign-stub` prints the intended commands; nothing is signed.
- **Upload to a central server**: history is plain JSONL so a later uploader
  (or a script run by IT) can collect it. Nothing is uploaded today.
- **macOS / Linux tray builds**: the code builds and its tests run on Linux;
  `internal/winutil` has non-Windows stand-ins (no single-instance lock, no
  start at login). systray on macOS needs cgo.
- **Proxy authentication** (NTLM / Kerberos / Basic): reported as `proxy-auth-407`.

## License

MIT. See [LICENSE](LICENSE). uPlot is MIT as well (`internal/web/assets/vendor/uplot/LICENSE`).
