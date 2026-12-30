# Changelog

## v0.4.4
### 12/30/2026
- Add `--date YYYY-MM-DD` flag to `betterpd stats` to show stats for a single day
- Add `--until YYYY-MM-DD` flag to `betterpd stats` to set an end date for the range
- Combine `--since` and `--until` for arbitrary date ranges (e.g. `--since 2026-12-01 --until 2026-12-15`)

## v0.4.3
### 12/16/2026
- Add `betterpd next` subcommand to show your next on-call shift
- Shows if you're currently on call and when your next shift starts
- Supports `--days N` flag to control look-ahead window (default 14 days)
- Fix self-update failing on Windows with "Access is denied" (Windows build only; you'll need to download this build manually once)

## v0.4.2
### 12/15/2026
- Show re-alert countdown on acknowledged incidents in list and detail views
- Show escalation and auto-resolve timers in detail view
- Add `timeUntil` relative time display (e.g. "re-alerts in 12m")

## v0.4.1
### 12/09/2026
- Add `C` (Shift-C) keybind to toggle cruise control
- Key hint bar is now two rows, centered, so all common keys fit

## v0.4.0
### 12/09/2026
- Scope 2 renamed "My Teams Alerts"; it now shows incidents on the _ops/_support escalation policies you're on
- Remove the `services` watchlist config option (unknown `services` keys in config.toml are ignored)
- Cruise control now only auto-acks in the Mine view

## v0.3.2
### 12/08/2026
- Fix snooze not working (upstream library omits required `From` header on PagerDuty snooze API call)

## v0.3.1
### 12/08/2026
- Push to backup is now bound to `P` (Shift-P) instead of `p`
- Thanks to Brian for the push to backup idea!

## v0.3.0
### 12/08/2026
- Add push to backup — press `p` to reassign selected incident(s) to the backup on-call person
- Add break mode — press `B` (Shift-B) to auto-push new alerts to backup while you're away
- Add watchlist view — configure `services` in config.toml to watch specific PagerDuty services (scope 2)
- Rename scope 2 from "My Teams" to "Watchlist" (falls back to team filter if no services configured)
- Fix team/watchlist view returning empty results (missing `include[]=teams` in PagerDuty API call)

## v0.2.2
### 12/01/2026
- Incident counter now persists across restarts (shows today's count from DB)

## v0.2.1
### 12/01/2026
- Add `--today` flag to `betterpd stats` for quick daily summary
- Fix incorrect avg/day calculation when using `--days 1`

## v0.2.0
### 11/30/2026
- Add incident history database — persistently tracks all incidents seen across sessions
- Add `betterpd stats` command — view incident statistics with scorecard and breakdowns by service and day of week
- Add `--days` and `--since` flags to `betterpd stats` for custom time ranges
- Add session incident counter — tracks unique incidents seen during the session, toggle with `#`
- Dropped Intel Mac (darwin/amd64) binary from releases — Apple Silicon only going forward

## v0.1.8
### 11/13/2026
- Additional UX improvements and internal refinements
- Minor visual enhancements

## v0.1.7
### 11/13/2026
- Internal UX refinements and visual polish
- Improved keyboard input handling

## v0.1.6
### 11/09/2026
- Add `betterpd blame` command for tracking on-call schedule changes
- Default view shows only future shifts affecting you — much less noise
- Add `--all` flag to include past (already-elapsed) shifts
- Add `--everyone` / `--team` flags to show changes for all users on configured schedules
- Group simultaneous changes under one header with compact inline periods

## v0.1.5
### 10/26/2026
- Add update checker — shows a banner in the header when a newer version is available
- Add `--update` flag to self-update by downloading the latest release binary

## v0.1.4
### 10/05/2026
- Display on-call schedules in header — shows who's on Primary and Backup with shift end times in local timezone
- Configurable schedule names via `schedule_names` in config.toml

## v0.1.3
### 09/23/2026
- Show version number in app header (injected at build time via ldflags)

## v0.1.2
### 09/23/2026
- Fix snoozing acknowledged incidents — PagerDuty only allows snoozing triggered incidents, so the app now re-triggers them first before snoozing

## v0.1.1
### 09/15/2026
- Add "ack all" keybinding (Shift-A) to acknowledge all triggered incidents in the current view

## v0.1.0
### 09/10/2026
- Initial release
