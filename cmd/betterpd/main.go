package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"betterpd/internal/blame"
	"betterpd/internal/config"
	"betterpd/internal/pd"
	"betterpd/internal/stats"
	"betterpd/internal/ui"
	"betterpd/internal/updater"
)

var version = "dev"

const usage = `betterpd - A better PagerDuty TUI dashboard

Usage:
  betterpd              Start the dashboard
  betterpd blame        Show on-call schedule changes
  betterpd blame --sync Force a fresh sync before showing changes
  betterpd blame --days N  Show changes from the last N days (default 30)
  betterpd stats        Show incident statistics
  betterpd stats --days N  Show stats from the last N days (default 30)
  betterpd stats --since YYYY-MM-DD  Show stats since a specific date
  betterpd stats --today    Show stats for today only
  betterpd --config     Interactive setup (creates config file)
  betterpd --update     Update to the latest release
  betterpd --help       Show this help

Keybindings:
  j/k, ↑/↓             Navigate incidents
  space                 Toggle select (for batch actions)
  a                     Acknowledge selected/current incident(s)
  x                     Resolve selected/current incident(s)
  p                     Push to backup on-call
  B                     Toggle break mode (auto-push to backup)
  s                     Snooze (pick duration)
  o                     Open incident in browser
  enter                 View incident details
  esc                   Back / close overlay
  r                     Force refresh
  1/2/3                 Switch scope: mine / watchlist / all
  ?                     Show keybindings help
  q, ctrl+c            Quit

Configuration:
  Config file: ~/.config/betterpd/config.toml
  Env var:     PAGERDUTY_TOKEN (overrides config file token)

  Run 'betterpd --config' to create the config file interactively.

  Config file format:
    token = "your-pagerduty-api-token"
    refresh_interval = "30s"
    default_scope = "mine"    # mine, team (watchlist), or all
`

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--help", "-h", "help":
			fmt.Print(usage)
			return
		case "--config", "--setup", "config", "setup":
			if err := config.RunSetup(); err != nil {
				fmt.Fprintf(os.Stderr, "Setup error: %v\n", err)
				os.Exit(1)
			}
			return
		case "--update", "update":
			selfUpdate()
			return
		case "blame", "--blame":
			runBlame()
			return
		case "stats", "--stats":
			runStats()
			return
		default:
			fmt.Fprintf(os.Stderr, "Unknown flag: %s\nRun 'betterpd --help' for usage.\n", os.Args[1])
			os.Exit(1)
		}
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	client, err := pd.NewClient(cfg.Token, cfg.UserID, cfg.UserEmail)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	scope := pd.ScopeMine
	switch cfg.DefaultScope {
	case "team":
		scope = pd.ScopeTeam
	case "all":
		scope = pd.ScopeAll
	}

	var scheduleIDs []string
	var scheduleMap map[string]string
	if len(cfg.ScheduleNames) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		scheduleMap, err = client.FindScheduleIDs(ctx, cfg.ScheduleNames)
		cancel()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Warning: could not look up schedules: %v\n", err)
		} else {
			for _, id := range scheduleMap {
				scheduleIDs = append(scheduleIDs, id)
			}
		}
	}

	if len(cfg.Services) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		serviceIDs, err := client.FindServiceIDs(ctx, cfg.Services)
		cancel()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Warning: could not look up services: %v\n", err)
		} else {
			client.SetServiceIDs(serviceIDs)
		}
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		epIDs, err := client.FindTeamEPIDs(ctx)
		cancel()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Warning: could not look up escalation policies: %v\n", err)
		} else {
			client.SetEPIDs(epIDs)
		}
	}

	incidentDB, err := stats.OpenDB()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: could not open incident history: %v\n", err)
	}
	if incidentDB != nil {
		defer incidentDB.Close()
	}

	app := ui.NewApp(ui.AppOptions{
		Client:             client,
		Scope:              scope,
		Interval:           cfg.RefreshInterval.Duration,
		Version:            version,
		ScheduleIDs:        scheduleIDs,
		ScheduleMap:        scheduleMap,
		ScheduleNames:      cfg.ScheduleNames,
		BlameSyncInterval:  cfg.BlameSyncInterval.Duration,
		BlameLookAheadDays: cfg.BlameLookAheadDays,
		IncidentDB:         incidentDB,
	})
	p := tea.NewProgram(app, tea.WithAltScreen())

	if _, err := p.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func runBlame() {
	fs := flag.NewFlagSet("blame", flag.ExitOnError)
	forceSync := fs.Bool("sync", false, "Force a fresh sync regardless of cooldown")
	days := fs.Int("days", 30, "Show changes from the last N days")
	showAll := fs.Bool("all", false, "Include past (already-elapsed) shifts")
	var showEveryone bool
	fs.BoolVar(&showEveryone, "everyone", false, "Show changes for all users, not just you")
	fs.BoolVar(&showEveryone, "team", false, "Show changes for all users, not just you")
	fs.Parse(os.Args[2:])

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	client, err := pd.NewClient(cfg.Token, cfg.UserID, cfg.UserEmail)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	if len(cfg.ScheduleNames) == 0 {
		fmt.Fprintln(os.Stderr, "No schedule_names configured. Run 'betterpd --config' or add schedule_names to config.toml.")
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	schedMap, err := client.FindScheduleIDs(ctx, cfg.ScheduleNames)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error looking up schedules: %v\n", err)
		os.Exit(1)
	}
	if len(schedMap) == 0 {
		fmt.Fprintln(os.Stderr, "No matching schedules found for configured schedule_names.")
		os.Exit(1)
	}

	store, err := blame.OpenDB()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	defer store.Close()

	syncCtx, syncCancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer syncCancel()

	result, err := blame.Sync(syncCtx, client, store, schedMap, cfg.BlameLookAheadDays, cfg.BlameSyncInterval.Duration, *forceSync)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Sync error: %v\n", err)
		os.Exit(1)
	}

	if result.IsInitial {
		blame.DisplayInitialSync(result.ScheduleCount, os.Stdout)
		return
	}

	since := time.Now().Add(-time.Duration(*days) * 24 * time.Hour)
	changes, err := store.ListChanges(since)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error listing changes: %v\n", err)
		os.Exit(1)
	}

	opts := blame.DisplayOptions{
		FutureOnly: !*showAll,
	}
	if !showEveryone {
		opts.UserID = cfg.UserID
	}
	changes = blame.FilterChanges(changes, opts)

	blame.DisplayChanges(changes, os.Stdout)
}

func runStats() {
	fs := flag.NewFlagSet("stats", flag.ExitOnError)
	days := fs.Int("days", 30, "Show stats from the last N days")
	since := fs.String("since", "", "Show stats since a specific date (YYYY-MM-DD)")
	today := fs.Bool("today", false, "Show stats for today only")
	fs.Parse(os.Args[2:])

	var sinceTime time.Time
	if *today {
		y, m, d := time.Now().Date()
		sinceTime = time.Date(y, m, d, 0, 0, 0, 0, time.Local)
	} else if *since != "" {
		t, err := time.Parse("2006-01-02", *since)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Invalid date format: %s (expected YYYY-MM-DD)\n", *since)
			os.Exit(1)
		}
		sinceTime = t
	} else {
		sinceTime = time.Now().Add(-time.Duration(*days) * 24 * time.Hour)
	}

	db, err := stats.OpenDB()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	defer db.Close()

	s, err := db.QueryStats(sinceTime)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error querying stats: %v\n", err)
		os.Exit(1)
	}

	var header string
	if *today {
		header = fmt.Sprintf("Incident Stats (today, %s)", time.Now().Format("Mon Jan 2"))
	} else {
		displayDays := *days
		if *since != "" {
			displayDays = int(time.Since(sinceTime).Hours()/24) + 1
		}
		header = fmt.Sprintf("Incident Stats (last %d days)", displayDays)
	}
	fmt.Printf("%s\n\n", header)
	stats.Display(os.Stdout, s)
}

func selfUpdate() {
	if version == "dev" {
		fmt.Fprintln(os.Stderr, "Cannot update a dev build. Install from a release binary.")
		os.Exit(1)
	}

	fmt.Printf("Checking for updates (current: %s)...\n", version)
	rel, err := updater.CheckLatest(version)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error checking for updates: %v\n", err)
		os.Exit(1)
	}

	if !rel.Newer {
		fmt.Printf("Already up to date (%s).\n", version)
		return
	}

	if rel.AssetURL == "" {
		fmt.Fprintf(os.Stderr, "No release binary available for your platform.\n")
		os.Exit(1)
	}

	fmt.Printf("Downloading %s...\n", rel.Version)
	if err := updater.SelfUpdate(rel.AssetURL); err != nil {
		fmt.Fprintf(os.Stderr, "Update failed: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("Updated betterpd to %s.\n", rel.Version)
}
