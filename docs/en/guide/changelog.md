# Changelog

This page records feature changes for each version of Browser Workshop, listed in reverse version order.

## Unreleased (2026-10-07 Automation Framework Integration)

> Extends bws from a browser version manager into a **browser supply layer for automation testing frameworks**: it exposes CDP / WebDriver endpoints and browser paths, and provides full lifecycle management for background instances. See [Automation Framework Integration](./automation.md).

### New Features

#### CDP Endpoint Exposure

- New `--cdp` option on `run`: injects `--remote-debugging-port=0`, `--remote-debugging-address=127.0.0.1`, `--disable-blink-features=AutomationControlled`
- Discovers the CDP WebSocket endpoint from the `DevToolsActivePort` file in the profile directory, falling back to `GET /json/version`
- Explicit user parameters such as `--remote-debugging-port` take precedence and are never overridden

#### Background Instance Lifecycle

- New `--daemon` option on `run`: runs in the background and registers into the instance registry (`bws-data/instances.json`)
- New `bws ps`: lists running background instances (checks PID liveness, prunes stale entries with a warning)
- New `bws stop` (alias `kill`): stops a specific instance or all instances, stopping the associated chromedriver too
- New `bws endpoint`: prints the CDP / WebDriver endpoints of an instance
- The instance registry uses file locking plus atomic writes for concurrency safety

#### Browser Path Output

- New `bws where` (alias `path`): prints the browser binary / install directory / profile path, making command substitution easy for Cypress and other frameworks

#### Unified Output Contract

- Automation-related commands (`run --automation/--daemon`, `where`, `endpoint`, `ps`, `stop`, `ls`) all support `--json`
- Unified envelope `{appname, version, timestamp, command, ok, data}`, or `{appname, version, timestamp, command, ok, error}` on failure, with language-neutral stable error codes
- stdout carries content only; stderr carries metadata only (banner, hints, warnings)

#### run Automation Mode Enhancements

- `--automation` is now a superset switch enabling both the CDP and WebDriver endpoints
- New `--endpoint-timeout` (endpoint discovery timeout, default 10s) and `--json` (JSON output)
- Endpoint-related failures never block the browser launch; the corresponding fields render as `null`

#### Client Auto-Update Check

- On startup the client checks serve for a newer client build at most once per day (requires a configured offline source, an interactive terminal, and non-`--json` mode)
- When a newer version exists it shows "current → new" and asks whether to update now; "yes" downloads and replaces immediately, "no" suppresses reminders for 24 hours
- `update`, `serve`, `help`, `version` and scripted/piped invocations skip the check
- The check time is recorded in `update-check.json` under the data directory; the check times out after 3s and failures are logged at debug level only

### Behavior Changes

- The client version now uses a date-based scheme (`yyyy.MM.dd`, e.g. `2026.10.07`) instead of semantic versions like `1.0.0`
- The version is taken from the git tag (tag rule: date, e.g. `v2026.10.07`, injected with the `v` prefix stripped); local builds fall back to the build date when HEAD is untagged. `--version`, the JSON envelope's `version` field, and the update command's version comparison all follow this scheme

### Bug Fixes

- Fixed `bws update` / startup auto-update copying a zip archive over the client executable when `bin/` stores zip packages: it now unpacks `bws.exe`/`bws`, applies executable permissions, and then replaces; the `/api/v1/bin` listing returns `.zip` files only, and packages must be named `bws_<version>_<platform>_<arch>.zip`
- Fixed `bws i` silently downloading the latest version when the requested version is absent from the remote source: it now reports that the version does not exist and lists the 3 nearest available versions before and after it (`bws dl` and `bws run` give the same hint when a version cannot be found); only channel aliases (`latest`/`beta`/`esr`, etc.) fall back to the newest version of that channel

## Unreleased (2026-09-30 Automation Driver Management)

> Adds automation driver (chromedriver) management, so browsers managed by bws can be attached directly by frameworks such as Selenium and WebdriverIO.

### New Features

#### Automation Driver Management (driver)

- New `bws driver` command (alias `drv`) to manage automation drivers (chromedriver)
- Subcommands: `list`/`ls`, `install`/`i`, `start`, `uninstall`/`rm`/`remove`
- Drivers are resolved on demand: the matching chromedriver is derived from the Chrome version
  - Chrome >= 115: resolved from the Chrome for Testing known-good versions manifest
  - Chrome < 115: falls back to the legacy chromedriver storage bucket
- Drivers are downloaded and extracted to `bws-data/drivers/chromedriver/<major>/`, with metadata recording the exact version
- Supports starting the driver process, listening on a port, and printing the WebDriver endpoint
- Command: `driver`/`drv`

#### run Automation Mode

- New `--automation` option on `run`: prepares a matching driver while launching the browser
- New `--webdriver` (WebDriver endpoint only), `--driver-port` (fixed port), `--driver-no-download` (disable auto-download)
- A driver start failure never blocks the browser launch; it only warns on stderr

#### serve Driver Hosting and Proxy

- New serve manifest endpoint `/api/v1/driver/manifest` resolving a driver build for a Chrome version
- New serve download endpoint `/api/v1/driver/download/{filename}`: hosted archives are served directly, otherwise fetched from upstream, cached, and served
- Driver index is persisted (`drivers-index.json`) so proxying survives restarts; falls back to the local index when upstream is unreachable
- When a client has a serve source configured, drivers are resolved and downloaded through it first

## v1.0.0-beta (2026-07-31 Config File Restructuring)

> Configuration file structure adjustment: INI configuration files moved to the executable directory.

- **Renamed config file**: Client configuration file `config.ini` renamed to `bws-client.ini`, unifying naming style with `bws-serve.ini`
- **Adjusted config file location**: `bws-client.ini` and `bws-serve.ini` moved from the data directory `bws-data/` to the same directory as the bws executable (binary directory)
- The data directory `bws-data/` now only stores runtime data (versions, cache, logs, Profiles, etc.), and no longer contains configuration files

## v1.0.0 (2026-09-23 Official Release)

> First official stable release. All core features are implemented, with stability polish and documentation completed.

### Core Features

#### Multi-Version Browser Management

- Supports Chrome, Firefox, and Chromium browsers
- Install and manage multiple versions simultaneously, fully isolated from each other
- Commands: `list`/`ls`, `info`/`show`, `install`/`i`, `uninstall`/`rm`, `run`/`r`, `use`/`u`, `download`/`dl`

#### Local Installation

- Auto-detect and install browser versions from directories or archives
- Smart filename recognition, no need to manually specify version info
- Batch directory installation support: `bws install -d <directory>`
- Single file installation support: `bws install --from-file <file>`

#### Remote Download

- Firefox: fetch version info via Mozilla Product Details API
- Supports multiple release channels: Stable, Beta, Dev, Canary, ESR
- Full or partial version number matching
- Command: `download`/`dl`

#### Isolated Execution

- Each version uses an independent user data directory (Profile), no interference
- Named profiles, profile reset, orphan profile cleanup
- Same named profile can be shared across versions
- Command: `profile`/`pf`

#### Offline Distribution Service

- Built-in `serve` command to set up LAN browser version distribution service
- Auto-sync (download binary packages from online sources), resumable downloads, checksum verification
- HTML page for manual sync triggering
- Scheduled sync (default once per day)
- Configuration persisted to `bws-serve.ini`, with `packages-dir` and `bin-dir` independent path options
- Command: `serve`/`sv`

#### Source Priority Mechanism

- Offline source (serve service) takes priority, built-in online source as fallback
- Source filtering by browser type: only queries sources that support the specified browser
- Source toggles: `serve-source`, `firefox-ftp`, independently enable/disable

#### Configuration Management

- All configuration managed uniformly via `bws cfg` command
- Config file automatically created in data directory (`config.ini`)
- First run automatically enters an initialization wizard guiding you through data directory, default browser, and offline (serve) source, with an explanation for every step; arrow keys to select, Enter to confirm (interactive terminal)
- After initialization, hints show how to modify configuration later (`bws config show` / `bws config set source`, etc.)
- Non-interactive environments (pipes/scripts) automatically fall back to default configuration without interruption
- `bws cfg get` (no arguments) lists all readable configuration keys and their aliases
- `bws cfg set` (no arguments or key only) lists all writable configuration keys with example values
- Configuration keys support multiple aliases: `language`→`lang`, `default-browser`→`browser`, etc.
- Command: `config`/`cfg`

#### Alias System

- Browser short aliases: `gc` (chrome), `ff` (firefox), `cm` (chromium)
- Command short aliases: `r` (run), `u` (use), `dl` (download), `cfg` (config), `sv` (serve), `cc` (cache), `pf` (profile), `dt` (doctor), `sc` (shortcut)
- Multi-name browser recognition: `chrome`/`googlechrome`/`google-chrome`, etc.

#### Desktop Shortcuts

- Create, remove, and list desktop shortcuts
- Cross-platform support: Windows (`.lnk`), Linux (`.desktop`), macOS (`.app`)
- Command: `shortcut`/`sc`

### Enhanced Features

#### Internationalization (i18n)

- Built-in Chinese and English, configurable via `bws cfg set language`
- External translation file override: create a JSON file at `<data-dir>/i18n/<lang>.json` to override built-in translations
- Auto-detect system language (reads `LANG`/`LANGUAGE` environment variables, defaults to Chinese if not set)
- Language template file `template.json` provided for contributors to add new languages

#### Command Typo Suggestions

- Automatically detects similar commands and suggests them when an unknown command is entered
- Based on Levenshtein edit distance algorithm, with prefix matching weighting and adjacent character swap detection
- Suggestions below 35% similarity are not shown to avoid irrelevant prompts
- Example: typing `bws insall` suggests `Did you mean "install"? (similarity: 96%)`

#### Plugin System

- Two plugin types: Lua script plugins (simple logic) and standalone process plugins (complex logic)
- Hook mechanism for injecting into core flow: `pre-run`, `post-run`, `pre-install`, `post-install`, `on-exit`
- Plugin marketplace via JSON index files hosted on GitHub/Gitee, no self-hosted server needed
- Three installation methods: Registry index, Git repository, local file
- SHA256 hash verification on plugin download to ensure file integrity
- Registry cache for 24 hours to avoid frequent downloads
- Commands: `bws plugin list/install/uninstall/search`

#### Proxy Support

- Global proxy configuration: set via `bws cfg set proxy <url>`, used for downloading browser packages and querying version sources
- Browser launch proxy: specify via `--proxy <url>` or use global config, `--no-proxy` to disable
- Supported protocols: HTTP, HTTPS, SOCKS5, SOCKS5h (DNS resolved through proxy)
- Chrome/Chromium uses `--proxy-server` flag, Firefox uses `user.js` written to profile directory

#### Fingerprint Isolation

- Command-line level basic fingerprint isolation, triggered by `--fingerprint` flag
- Preset modes: `standard` (basic protection), `random` (random fingerprint), `none` (no isolation)
- Random fingerprint includes: User-Agent (Windows/Mac/Linux sets), language (7 options), resolution (8 options), DPR
- WebRTC randomly disabled or proxied, WebGL 50% chance disabled, virtual media devices always enabled
- Custom JSON configuration and file loading supported

#### ESR Channel Support

- `default-channel` configuration supports `esr` as a valid value
- Full support for Firefox ESR version querying, downloading, and installation
- Version number recognition supports `esr` suffix (e.g., `115.6.0esr`)

### Other Features

- **Portable mode**: data stored in `bws-data/` next to the executable, fully portable
- **Logging system**: leveled logging, file log at DEBUG level, console log at INFO level
- **System integration**: auto-detects system-installed browser versions
- **Architecture compatibility**: auto-detects architecture compatibility, x64 can run x86 versions
- **Disk check**: checks available disk space before downloading
- **Repository management**: local binary repository scanning and management
- **Health check**: `bws doctor`/`dt` system health check
- **Multi-format archives**: supports zip, 7z, tar.gz, tar.bz2, tar.xz, .exe, etc., with magic byte detection

### Supported Archive Formats

| Format | Description |
|--------|-------------|
| `.zip` / `.jar` / `.apk` / `.war` | Native Go support |
| `.7z` | bodgit/sevenzip library |
| `.tar.gz` / `.tar.bz2` / `.tar.xz` / `.tar.zst` | Corresponding compression library + tar |
| `.exe` | Self-extracting (zip header detection) |

> Not supported: `.rar`, `.msi`, `.deb`, `.rpm`, `.iso`, `.wim`
