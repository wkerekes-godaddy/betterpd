This was ~~all~~ mostly written by Claude.  Just download the binary from the [Releases](https://github.com/wkerekes-godaddy/betterpd/releases/latest) page.  That's probably easier.

---

# betterpd

A terminal UI for PagerDuty. View, acknowledge, resolve, and ~~snooze~~* incidents without leaving your terminal.
Built with [Bubble Tea](https://github.com/charmbracelet/bubbletea) and [Lip Gloss](https://github.com/charmbracelet/lipgloss).

## Install
❗Requires a Pagerduty API key ❗

Download the [latest release](https://github.com/wkerekes-godaddy/betterpd/releases/latest).

Optionally place the binary in a folder in your $PATH, or call it with the full path to the file.

Grant execute permission with `chmod +x ./betterpd`

### Bonus installation steps for Mac:
MacOS will try to stop `betterpd` from running because of security settings.  There are two options to get around this:

1. Try running it once, then open System Settings → Privacy & Security. Under the security warning, click Open Anyway, authenticate, and confirm.
2. Remove the quarantine attribute from the executable.  Change the path if you saved this to somewhere other than `~/bin/betterpd`.
    ```
    xattr -d com.apple.quarantine ~/bin/betterpd
    ```
<!--
```
go install ./cmd/betterpd
```

Or build locally:

```
make build        # outputs to bin/betterpd
```
-->
## Setup

Run the interactive setup to create your config file:

```
betterpd --config
```

This creates `~/.config/betterpd/config.toml`. You'll need:

- A PagerDuty [REST API user token](https://support.pagerduty.com/main/docs/api-access-keys#generate-a-user-token-rest-api-key)
- Your PagerDuty user ID (from your profile URL)

Alternatively, set `PAGERDUTY_TOKEN` as an environment variable and edit `config.toml.example` as a reference.

## Usage

```
betterpd              # start the dashboard
betterpd --config     # interactive setup
betterpd --help       # show help
```

## Keybindings

| Key | Action |
|-----|--------|
| `j`/`k`, `↑`/`↓` | Navigate incidents |
| `space` | Toggle select (for batch actions) |
| `a` | Acknowledge selected/current incident(s) |
| `A` | Acknowledge all triggered incidents |
| `x` | Resolve selected/current incident(s) |
| `s` | Snooze (pick duration) |
| `o` | Open incident in browser |
| `t` | Triage with Claude |
| `enter` | View incident details |
| `esc` | Back / close overlay |
| `r` | Force refresh |
| `1`/`2`/`3` | Switch scope: mine / team / all |
| `?` | Show keybindings help |
| `q`, `ctrl+c` | Quit |

## Configuration

```toml
# PagerDuty API token
token = ""

# Your PagerDuty user ID (from your profile URL)
user_id = ""

# This field is only used if you have a free Pagerduty account.
# For paid accounts, leave this section commented out.
# Your PagerDuty email (used as 'From' header for ack/resolve)
#user_email = ""

# How often to poll for updates
refresh_interval = "30s"

# Default scope: "mine", "team", or "all"
default_scope = "mine"
```

* Snoozing an alert is questionable at best.  Sometimes it works, sometimes it doesn't.  This might be a limit of the API.

## Claude triage

Press `t` on an incident (list or detail view) to launch an interactive Claude Code session seeded with that incident and its alerts. When you exit Claude, the dashboard resumes and refreshes.

Config keys:

- `triage_dir`: directory to run Claude in, so it picks up that directory's CLAUDE.md, MCP servers and skills. A leading `~/` is expanded. Defaults to the directory betterpd was started in. If the path is missing or not a directory, betterpd falls back to that directory without an error.
- `triage_command`: one executable name or path (default `claude`). No arguments are allowed, so `claude --model x` reports "triage command not found". Use a wrapper script for extra flags.

Requires the Claude Code CLI to be installed and logged in.

### Security

The prompt includes text from PagerDuty (incident titles and alert bodies) that anyone who can fire an alert may control. betterpd marks it as untrusted data and strips control characters, but that reduces prompt injection and cannot prevent it. The real control is Claude Code's permission settings in `triage_dir`: avoid pre-approving broad tools there (shell with curl, WebFetch, file Read, write tools). betterpd removes `PAGERDUTY_TOKEN` from the environment it gives Claude, but the token stored in `~/.config/betterpd/config.toml` can still be read by any tool that is allowed to read files, so scope file access in `triage_dir` accordingly.
