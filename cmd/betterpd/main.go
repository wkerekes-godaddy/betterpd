package main

import (
	"context"
	"flag"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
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
  betterpd stats --until YYYY-MM-DD  Show stats up to a specific date
  betterpd stats --date YYYY-MM-DD   Show stats for a single day
  betterpd stats --today    Show stats for today only
  betterpd next         Show your next on-call shift
  betterpd next --days N   Look-ahead window in days (default 14)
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
  1/2/3                 Switch scope: mine / team alerts / all
  ?                     Show keybindings help
  q, ctrl+c            Quit

Configuration:
  Config file: ~/.config/betterpd/config.toml
  Env var:     PAGERDUTY_TOKEN (overrides config file token)

  Run 'betterpd --config' to create the config file interactively.

  Config file format:
    token = "your-pagerduty-api-token"
    refresh_interval = "30s"
    default_scope = "mine"    # mine, team, or all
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
		case "next", "--next":
			runNext()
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

	epCtx, epCancel := context.WithTimeout(context.Background(), 10*time.Second)
	epIDs, err := client.FindTeamEPIDs(epCtx)
	epCancel()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: could not look up escalation policies: %v\n", err)
	} else {
		client.SetEPIDs(epIDs)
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
	until := fs.String("until", "", "Show stats up to a specific date (YYYY-MM-DD)")
	date := fs.String("date", "", "Show stats for a single day (YYYY-MM-DD)")
	today := fs.Bool("today", false, "Show stats for today only")
	fs.Parse(os.Args[2:])

	if *date != "" && (*since != "" || *until != "") {
		fmt.Fprintln(os.Stderr, "Cannot use --date with --since or --until")
		os.Exit(1)
	}

	now := time.Now()
	var sinceTime, untilTime time.Time

	if *date != "" {
		t, err := time.Parse("2006-01-02", *date)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Invalid date format: %s (expected YYYY-MM-DD)\n", *date)
			os.Exit(1)
		}
		sinceTime = t
		untilTime = t.AddDate(0, 0, 1)
	} else if *today {
		y, m, d := now.Date()
		sinceTime = time.Date(y, m, d, 0, 0, 0, 0, time.Local)
		untilTime = sinceTime.AddDate(0, 0, 1)
	} else {
		if *since != "" {
			t, err := time.Parse("2006-01-02", *since)
			if err != nil {
				fmt.Fprintf(os.Stderr, "Invalid date format: %s (expected YYYY-MM-DD)\n", *since)
				os.Exit(1)
			}
			sinceTime = t
		} else {
			sinceTime = now.Add(-time.Duration(*days) * 24 * time.Hour)
		}

		if *until != "" {
			t, err := time.Parse("2006-01-02", *until)
			if err != nil {
				fmt.Fprintf(os.Stderr, "Invalid date format: %s (expected YYYY-MM-DD)\n", *until)
				os.Exit(1)
			}
			untilTime = t.AddDate(0, 0, 1)
		} else {
			untilTime = now
		}
	}

	db, err := stats.OpenDB()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	defer db.Close()

	s, err := db.QueryStats(sinceTime, untilTime)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error querying stats: %v\n", err)
		os.Exit(1)
	}

	var header string
	if *date != "" {
		header = fmt.Sprintf("Incident Stats (%s)", sinceTime.Format("Mon Jan 2, 2006"))
	} else if *today {
		header = fmt.Sprintf("Incident Stats (today, %s)", now.Format("Mon Jan 2"))
	} else {
		displayDays := int(untilTime.Sub(sinceTime).Hours()/24)
		if displayDays < 1 {
			displayDays = 1
		}
		header = fmt.Sprintf("Incident Stats (last %d days)", displayDays)
	}
	fmt.Printf("%s\n\n", header)
	stats.Display(os.Stdout, s)
}

func runNext() {
	fs := flag.NewFlagSet("next", flag.ExitOnError)
	days := fs.Int("days", 14, "Look-ahead window in days")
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

	idToName := make(map[string]string)
	for name, id := range schedMap {
		idToName[id] = name
	}

	now := time.Now()
	until := now.Add(time.Duration(*days) * 24 * time.Hour)

	type shift struct {
		schedule string
		start    time.Time
		end      time.Time
	}

	var currentShifts []shift
	var nextShifts []shift

	for name, id := range schedMap {
		entries, err := client.GetRenderedSchedule(ctx, id, now, until)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Warning: could not fetch schedule %s: %v\n", name, err)
			continue
		}
		shortName := shortScheduleName(name)
		for _, e := range entries {
			if e.UserID != cfg.UserID {
				continue
			}
			if e.Start.Before(now) && e.End.After(now) {
				currentShifts = append(currentShifts, shift{shortName, e.Start, e.End})
			} else if e.Start.After(now) {
				nextShifts = append(nextShifts, shift{shortName, e.Start, e.End})
			}
		}
	}

	sort.Slice(currentShifts, func(i, j int) bool { return currentShifts[i].end.Before(currentShifts[j].end) })
	sort.Slice(nextShifts, func(i, j int) bool { return nextShifts[i].start.Before(nextShifts[j].start) })

	if len(currentShifts) == 0 && len(nextShifts) == 0 {
		fmt.Printf("No upcoming on-call shifts in the next %d days.\n", *days)
		return
	}

	for _, s := range currentShifts {
		remaining := formatDuration(time.Until(s.end))
		fmt.Printf("On call NOW — %s (ends in %s, %s)\n", s.schedule, remaining, s.end.Local().Format("Mon Jan 2 3:04 PM"))
	}

	if len(nextShifts) > 0 {
		s := nextShifts[0]
		until := formatDuration(time.Until(s.start))
		fmt.Printf("Next shift:  %s — %s – %s (in %s)\n",
			s.schedule,
			s.start.Local().Format("Mon Jan 2 3:04 PM"),
			s.end.Local().Format("Mon Jan 2 3:04 PM"),
			until)
	}
}

func shortScheduleName(name string) string {
	if idx := strings.LastIndex(name, "/"); idx >= 0 {
		return name[idx+1:]
	}
	return name
}

func formatDuration(d time.Duration) string {
	if d < 0 {
		d = -d
	}
	totalMinutes := int(math.Round(d.Minutes()))
	days := totalMinutes / (60 * 24)
	hours := (totalMinutes % (60 * 24)) / 60
	minutes := totalMinutes % 60

	var parts []string
	if days > 0 {
		parts = append(parts, fmt.Sprintf("%dd", days))
	}
	if hours > 0 {
		parts = append(parts, fmt.Sprintf("%dh", hours))
	}
	if days == 0 && minutes > 0 {
		parts = append(parts, fmt.Sprintf("%dm", minutes))
	}
	if len(parts) == 0 {
		return "0m"
	}
	return strings.Join(parts, " ")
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
