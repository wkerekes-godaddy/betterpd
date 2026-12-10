package ui

import (
	"context"
	"fmt"
	"io"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"

	"betterpd/internal/blame"
	"betterpd/internal/pd"
	"betterpd/internal/stats"
	"betterpd/internal/updater"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type view int

const (
	viewList view = iota
	viewDetail
	viewSnooze
	viewHelp
)

type incidentsFetchedMsg struct {
	scope     pd.Scope
	incidents []pd.Incident
	err       error
}

type oncallFetchedMsg struct {
	entries []pd.OnCallEntry
	err     error
}

type actionCompleteMsg struct {
	action string
	err    error

	// snoozedIDs/snoozedUntil are set only for a successful snooze action,
	// so the app can record which incidents the user actually snoozed.
	snoozedIDs   []string
	snoozedUntil time.Time
}

type updateAvailableMsg struct{ version string }

type blameSyncDoneMsg struct{ err error }

type zenExpiredMsg struct{}

type partyTickMsg struct{}

type fireTickMsg struct{}

type fireExpiredMsg struct{}

type tickMsg time.Time

type App struct {
	client   *pd.Client
	scope    pd.Scope
	interval time.Duration

	view     view
	prevView view
	list     incidentList
	detail   incidentDetail
	snooze   snoozePicker
	help     helpOverlay
	status   statusBar
	width    int
	height   int
	loading  bool
	err      error

	// snoozed tracks incidents the user has actually snoozed (via the 's'
	// action), keyed by incident ID, so the list can show "snoozed" only
	// for those — not for every acknowledged incident with a pending
	// auto-unacknowledge timeout.
	snoozed     map[string]time.Time
	version          string
	updateAvailable  string
	scheduleIDs      []string
	scheduleMap      map[string]string
	scheduleNames    []string
	oncall           []pd.OnCallEntry

	blameSyncInterval  time.Duration
	blameLookAheadDays int

	incidentDB      *stats.DB
	incidentCounter int
	showCounter     bool

	cheatBuf      string
	cheatLastKey  time.Time
	autoAck       bool
	// listScope is the scope the displayed incidents were fetched for; it
	// can lag a.scope while a fetch for a newly selected scope is in flight.
	listScope     pd.Scope
	partyMode     bool
	partyColorIdx int
	zenMode       bool
	coffeeBreak   bool
	fineMode      bool
	fire          *fireGrid
	worseName     bool
	mondayMode    bool
	mondayIdx     int
}

type AppOptions struct {
	Client             *pd.Client
	Scope              pd.Scope
	Interval           time.Duration
	Version            string
	ScheduleIDs        []string
	ScheduleMap        map[string]string
	ScheduleNames      []string
	BlameSyncInterval  time.Duration
	BlameLookAheadDays int
	IncidentDB         *stats.DB
}

func NewApp(opts AppOptions) *App {
	return &App{
		client:             opts.Client,
		scope:              opts.Scope,
		interval:           opts.Interval,
		list:               newIncidentList(),
		snooze:             newSnoozePicker(),
		status:             statusBar{orgName: opts.Client.OrgName()},
		loading:            true,
		snoozed:            make(map[string]time.Time),
		incidentDB:         opts.IncidentDB,
		version:            opts.Version,
		scheduleIDs:        opts.ScheduleIDs,
		scheduleMap:        opts.ScheduleMap,
		scheduleNames:      opts.ScheduleNames,
		blameSyncInterval:  opts.BlameSyncInterval,
		blameLookAheadDays: opts.BlameLookAheadDays,
	}
}

func (a *App) Init() tea.Cmd {
	cmds := []tea.Cmd{a.fetchIncidents(), a.tick(), a.checkForUpdate()}
	if len(a.scheduleIDs) > 0 {
		cmds = append(cmds, a.fetchOnCall())
	}
	if len(a.scheduleMap) > 0 {
		cmds = append(cmds, a.blameSync())
	}
	return tea.Batch(cmds...)
}

func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.width = msg.Width
		a.height = msg.Height
		a.status.width = msg.Width
		a.list.setSize(msg.Width, msg.Height-5)
		a.detail.width = msg.Width
		a.detail.height = msg.Height - 5
		return a, nil

	case incidentsFetchedMsg:
		if msg.scope != a.scope {
			// Result for a scope the user has since left; the fetch for the
			// current scope is still in flight and will update the list.
			return a, nil
		}
		a.loading = false
		if msg.err != nil {
			a.err = msg.err
			a.status.setMessage(styleError.Render("Error: " + msg.err.Error()))
		} else {
			a.err = nil
			a.applySnoozeState(msg.incidents)
			a.list.setIncidents(msg.incidents)
			a.listScope = msg.scope
			if a.incidentDB != nil {
				a.incidentDB.RecordIncidents(msg.incidents)
				a.incidentCounter = a.incidentDB.CountToday()
			}
			a.status.lastRefresh = time.Now()
			a.status.count = len(msg.incidents)
		}
		var cmds []tea.Cmd
		if cmd := a.autoAction(); cmd != nil {
			cmds = append(cmds, cmd)
		}
		if cmd := a.breakAction(); cmd != nil {
			cmds = append(cmds, cmd)
		}
		if len(cmds) > 0 {
			return a, tea.Batch(cmds...)
		}
		return a, nil

	case zenExpiredMsg:
		a.zenMode = false
		return a, nil

	case fireTickMsg:
		if a.fineMode && a.fire != nil {
			a.fire.step()
			return a, a.fireTick()
		}
		return a, nil

	case fireExpiredMsg:
		a.fineMode = false
		a.fire = nil
		return a, nil

	case actionCompleteMsg:
		if msg.err != nil {
			a.status.setMessage(styleError.Render("Error: " + msg.err.Error()))
		} else {
			a.status.setMessage(styleSuccess.Render(msg.action))
			a.list.clearSelection()
			for _, id := range msg.snoozedIDs {
				a.snoozed[id] = msg.snoozedUntil
			}
		}
		return a, a.fetchIncidents()

	case oncallFetchedMsg:
		if msg.err == nil {
			a.oncall = msg.entries
		}
		return a, nil

	case updateAvailableMsg:
		a.updateAvailable = msg.version
		return a, nil

	case blameSyncDoneMsg:
		// Background blame sync completed — silently discard for now.
		// Future: surface a notification if changes were detected.
		return a, nil

	case partyTickMsg:
		if a.partyMode {
			a.partyColorIdx++
			return a, a.partyTick()
		}
		return a, nil

	case tickMsg:
		if a.mondayMode {
			a.mondayIdx++
		}
		cmds := []tea.Cmd{a.fetchIncidents(), a.tick()}
		if len(a.scheduleIDs) > 0 {
			cmds = append(cmds, a.fetchOnCall())
		}
		return a, tea.Batch(cmds...)

	case tea.KeyMsg:
		return a.handleKey(msg)
	}

	if a.view == viewList {
		var cmd tea.Cmd
		a.list, cmd = a.list.Update(msg)
		return a, cmd
	}

	return a, nil
}

func (a *App) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if cmd := a.checkCheatCode(msg); cmd != nil {
		return a, cmd
	}

	// Global keys
	switch {
	case msg.String() == "q" || msg.String() == "ctrl+c":
		if a.view == viewList {
			return a, tea.Quit
		}
		a.view = viewList
		return a, nil
	case msg.String() == "esc":
		if a.view != viewList {
			a.view = viewList
			return a, nil
		}
	}

	switch a.view {
	case viewSnooze:
		return a.handleSnoozeKey(msg)
	case viewHelp:
		if msg.String() == "?" || msg.String() == "esc" {
			a.view = viewList
		}
		return a, nil
	case viewDetail:
		return a.handleDetailKey(msg)
	default:
		return a.handleListKey(msg)
	}
}

func (a *App) handleListKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case " ":
		a.list.toggleSelect()
		// move cursor down after selecting
		var cmd tea.Cmd
		a.list, cmd = a.list.Update(tea.KeyMsg{Type: tea.KeyDown})
		return a, cmd
	case "a":
		ids := a.list.selectedIDs()
		if len(ids) > 0 {
			return a, a.acknowledge(ids)
		}
	case "A":
		ids := a.list.triggeredIDs()
		if len(ids) > 0 {
			return a, a.acknowledge(ids)
		}
	case "x":
		ids := a.list.selectedIDs()
		if len(ids) > 0 {
			return a, a.resolve(ids)
		}
	case "P":
		ids := a.list.selectedIDs()
		if len(ids) > 0 {
			userID, userName := a.backupOnCallUserID()
			if userID == "" {
				a.status.setMessage(styleError.Render("No backup on-call user found"))
				return a, nil
			}
			return a, a.reassign(ids, userID, userName)
		}
	// case "P":
	// 	ids := a.list.triggeredIDs()
	// 	if len(ids) > 0 {
	// 		userID, userName := a.backupOnCallUserID()
	// 		if userID == "" {
	// 			a.status.setMessage(styleError.Render("No backup on-call user found"))
	// 			return a, nil
	// 		}
	// 		return a, a.reassign(ids, userID, userName)
	// 	}
	case "C":
		a.autoAck = !a.autoAck
		if a.autoAck {
			if a.scope != pd.ScopeMine {
				a.status.setMessage(styleCheatActive.Render("CRUISE CONTROL ENGAGED (paused outside Mine view)"))
				return a, nil
			}
			a.status.setMessage(styleCheatActive.Render("CRUISE CONTROL ENGAGED"))
			return a, a.autoAction()
		}
		a.status.setMessage(styleSuccess.Render("Cruise control disengaged"))
		return a, nil
	case "B":
		a.coffeeBreak = !a.coffeeBreak
		if a.coffeeBreak {
			userID, _ := a.backupOnCallUserID()
			if userID == "" {
				a.coffeeBreak = false
				a.status.setMessage(styleError.Render("Cannot enter break mode: no backup on-call user found"))
				return a, nil
			}
			a.status.setMessage(styleCoffee.Render("Break mode ON — alerts will be pushed to backup"))
			return a, a.breakModePush()
		}
		a.status.setMessage(styleSuccess.Render("Break mode OFF"))
		return a, nil
	case "s":
		if a.list.currentIncident() != nil {
			a.prevView = viewList
			a.view = viewSnooze
			a.snooze = newSnoozePicker()
		}
		return a, nil
	case "o":
		if inc := a.list.currentIncident(); inc != nil {
			return a, openBrowser(inc.HTMLURL)
		}
	case "enter":
		if inc := a.list.currentIncident(); inc != nil {
			a.detail.incident = inc
			a.view = viewDetail
		}
		return a, nil
	case "r":
		a.loading = true
		return a, a.fetchIncidents()
	case "1":
		a.scope = pd.ScopeMine
		a.status.scope = a.scope
		a.loading = true
		return a, a.fetchIncidents()
	case "2":
		a.scope = pd.ScopeTeam
		a.status.scope = a.scope
		a.loading = true
		return a, a.fetchIncidents()
	case "3":
		a.scope = pd.ScopeAll
		a.status.scope = a.scope
		a.loading = true
		return a, a.fetchIncidents()
	case "#":
		a.showCounter = !a.showCounter
		return a, nil
	case "?":
		a.view = viewHelp
		return a, nil
	}

	var cmd tea.Cmd
	a.list, cmd = a.list.Update(msg)
	return a, cmd
}

func (a *App) handleDetailKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "a":
		if a.detail.incident != nil {
			return a, a.acknowledge([]string{a.detail.incident.ID})
		}
	case "x":
		if a.detail.incident != nil {
			return a, a.resolve([]string{a.detail.incident.ID})
		}
	case "P":
		if a.detail.incident != nil {
			userID, userName := a.backupOnCallUserID()
			if userID == "" {
				a.status.setMessage(styleError.Render("No backup on-call user found"))
				return a, nil
			}
			return a, a.reassign([]string{a.detail.incident.ID}, userID, userName)
		}
	case "s":
		if a.detail.incident != nil {
			a.prevView = viewDetail
			a.view = viewSnooze
			a.snooze = newSnoozePicker()
		}
	case "o":
		if a.detail.incident != nil {
			return a, openBrowser(a.detail.incident.HTMLURL)
		}
	}
	return a, nil
}

func (a *App) handleSnoozeKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "enter":
		var ids []string
		if a.prevView == viewDetail && a.detail.incident != nil {
			ids = []string{a.detail.incident.ID}
		} else {
			ids = a.list.selectedIDs()
		}
		duration := a.snooze.selectedDuration()
		a.view = a.prevView
		if len(ids) > 0 {
			return a, a.snoozeIncidents(ids, duration)
		}
		return a, nil
	case "esc":
		a.view = a.prevView
		return a, nil
	default:
		var cmd tea.Cmd
		a.snooze, cmd = a.snooze.Update(msg)
		return a, cmd
	}
}

func (a *App) View() string {
	if a.width == 0 {
		return "Loading..."
	}

	var content string

	switch a.view {
	case viewDetail:
		content = a.detail.View()
	case viewHelp:
		content = a.centerOverlay(a.help.View())
	case viewSnooze:
		bg := a.list.View()
		overlay := a.centerOverlay(a.snooze.View())
		content = a.overlayOn(bg, overlay)
	default:
		appName := "betterpd"
		if a.worseName {
			appName = "could be betterpd"
		}
		var title string
		if a.partyMode {
			title = a.renderPartyTitle()
		} else {
			title = styleTitle.Render(appName)
		}
		header := title + " " + styleHelp.Render(a.version)
		if badge := a.cruiseBadge(); badge != "" {
			header += " " + styleCheatActive.Render(badge)
		}
		if a.coffeeBreak {
			header += " " + styleCoffee.Render("[☕ BREAK]")
		}
		if a.updateAvailable != "" {
			header += " " + styleUpdateBanner.Render("Update available: "+a.updateAvailable+" — run betterpd --update")
		}
		if a.loading {
			header += " " + styleHelp.Render("loading...")
		}
		if oc := a.renderOnCall(); oc != "" {
			header += "    " + oc
		}
		if a.fineMode && a.fire != nil {
			content = a.fire.renderWithMessage("This is fine.")
		} else if a.zenMode {
			content = header + "\n" + a.centerOverlay(styleZen.Render("Everything is fine."))
		} else {
			content = header + "\n" + a.list.View()
		}
	}

	// Reserve space for the key hint bar (2 rows) and status bar
	available := a.height - 4
	contentStyle := lipgloss.NewStyle().Height(available).MaxHeight(available)

	a.status.incidentsSeen = a.incidentCounter
	a.status.showIncidentsSeen = a.showCounter

	if a.mondayMode {
		a.status.mondayQuip = mondayQuips[a.mondayIdx%len(mondayQuips)]
	} else {
		a.status.mondayQuip = ""
	}
	return contentStyle.Render(content) + "\n" + renderKeyBar(a.width) + "\n" + a.status.View()
}

func (a *App) centerOverlay(s string) string {
	return lipgloss.Place(a.width, a.height-4, lipgloss.Center, lipgloss.Center, s)
}

func (a *App) overlayOn(bg, overlay string) string {
	_ = bg
	return overlay
}

// Commands

// apiTimeout bounds every PagerDuty API call so a stalled request surfaces
// as a visible error instead of leaving the UI silently hanging forever.
const apiTimeout = 15 * time.Second

func (a *App) fetchIncidents() tea.Cmd {
	scope := a.scope
	client := a.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), apiTimeout)
		defer cancel()
		incidents, err := client.ListIncidents(ctx, scope)
		return incidentsFetchedMsg{scope: scope, incidents: incidents, err: err}
	}
}

// applySnoozeState overlays the app's locally-tracked snooze state onto
// freshly-fetched incidents, and forgets any snooze that has expired.
func (a *App) applySnoozeState(incidents []pd.Incident) {
	now := time.Now()
	for i := range incidents {
		until, ok := a.snoozed[incidents[i].ID]
		if ok && until.After(now) {
			incidents[i].SnoozedUntil = until
		} else if ok {
			delete(a.snoozed, incidents[i].ID)
		}
	}
}

func (a *App) fetchOnCall() tea.Cmd {
	client := a.client
	ids := a.scheduleIDs
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), apiTimeout)
		defer cancel()
		entries, err := client.ListOnCall(ctx, ids)
		return oncallFetchedMsg{entries: entries, err: err}
	}
}

func (a *App) renderOnCall() string {
	if len(a.oncall) == 0 {
		return ""
	}
	var parts []string
	for _, oc := range a.oncall {
		name := oc.ScheduleName
		if idx := strings.LastIndex(name, "/"); idx >= 0 {
			name = name[idx+1:]
		}
		s := styleTitle.Render(name) + styleHelp.Render(": ") + oc.UserName
		if !oc.EndTime.IsZero() {
			s += styleHelp.Render(" until ") + oc.EndTime.Local().Format("3:04pm")
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, styleHelp.Render("  ·  "))
}

func (a *App) blameSync() tea.Cmd {
	client := a.client
	schedMap := a.scheduleMap
	lookAhead := a.blameLookAheadDays
	interval := a.blameSyncInterval
	return func() tea.Msg {
		store, err := blame.OpenDB()
		if err != nil {
			return blameSyncDoneMsg{err: err}
		}
		defer store.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()

		_, err = blame.Sync(ctx, client, store, schedMap, lookAhead, interval, false)
		return blameSyncDoneMsg{err: err}
	}
}

func (a *App) checkForUpdate() tea.Cmd {
	v := a.version
	return func() tea.Msg {
		rel, err := updater.CheckLatest(v)
		if err != nil || rel == nil || !rel.Newer {
			return nil
		}
		return updateAvailableMsg{version: rel.Version}
	}
}

func (a *App) tick() tea.Cmd {
	interval := a.interval
	return tea.Tick(interval, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}

func (a *App) acknowledge(ids []string) tea.Cmd {
	client := a.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), apiTimeout)
		defer cancel()
		err := client.Acknowledge(ctx, ids)
		return actionCompleteMsg{action: fmt.Sprintf("Acknowledged %d incident(s)", len(ids)), err: err}
	}
}

func (a *App) resolve(ids []string) tea.Cmd {
	client := a.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), apiTimeout)
		defer cancel()
		err := client.Resolve(ctx, ids)
		return actionCompleteMsg{action: fmt.Sprintf("Resolved %d incident(s)", len(ids)), err: err}
	}
}

func (a *App) backupOnCallUserID() (userID string, userName string) {
	if len(a.scheduleNames) < 2 || len(a.oncall) == 0 {
		return "", ""
	}
	backupName := a.scheduleNames[1]
	for _, oc := range a.oncall {
		if strings.Contains(oc.ScheduleName, backupName) {
			return oc.UserID, oc.UserName
		}
	}
	return "", ""
}

func (a *App) reassign(ids []string, userID string, userName string) tea.Cmd {
	client := a.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), apiTimeout)
		defer cancel()
		err := client.Reassign(ctx, ids, userID)
		return actionCompleteMsg{action: fmt.Sprintf("Pushed %d incident(s) to %s", len(ids), userName), err: err}
	}
}

func (a *App) breakModePush() tea.Cmd {
	userID, userName := a.backupOnCallUserID()
	if userID == "" {
		return nil
	}
	var ids []string
	for _, inc := range a.list.allIncidents() {
		if inc.Status == "triggered" && inc.AssignedTo != userName {
			ids = append(ids, inc.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	return a.reassign(ids, userID, userName)
}

func (a *App) breakAction() tea.Cmd {
	if !a.coffeeBreak {
		return nil
	}
	return a.breakModePush()
}

func (a *App) snoozeIncidents(ids []string, duration time.Duration) tea.Cmd {
	client := a.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), apiTimeout)
		defer cancel()
		for _, id := range ids {
			if err := client.Snooze(ctx, id, duration); err != nil {
				return actionCompleteMsg{action: "snooze", err: err}
			}
		}
		return actionCompleteMsg{
			action:       fmt.Sprintf("Snoozed %d incident(s) for %s", len(ids), duration),
			err:          nil,
			snoozedIDs:   ids,
			snoozedUntil: time.Now().Add(duration),
		}
	}
}

const (
	cheatBufMax  = 16
	cheatPrefix  = "bpd"
	cheatUp      = '\x01'
	cheatDown    = '\x02'
	cheatLeft    = '\x03'
	cheatRight   = '\x04'
)

var konamiCode = string([]byte{
	cheatUp, cheatUp, cheatDown, cheatDown,
	cheatLeft, cheatRight, cheatLeft, cheatRight,
	'b', 'a',
})

var textCheatCodes = []string{
	"bpdcruise", "bpdwoosah", "bpdrage", "bpdcalm", "bpdcoffee",
	"bpdfine", "bpdshrug", "bpdmeh", "bpdmonday", "bpdhelp", "bpdparty",
}

var mondayQuips = []string{
	"I didn't sign up for this",
	"Have you tried turning it off and on again",
	"This is a growth opportunity",
	"Per my last escalation",
	"It's not a bug, it's a feature",
	"Maybe the real incident was the friends we made along the way",
	"Sounds like a Monday problem",
	"I'm not paid enough for this",
	"That's a future-me problem",
	"This is above my pay grade",
	"Working as designed (by Satan)",
	"It works on my machine",
}

var sarcasticHelp = []string{
	"Have you tried acknowledging it?",
	"The alerts will stop when the problems stop.",
	"Maybe the real incident was the friends we made along the way.",
	"Just close your laptop. Problem solved.",
	"Have you considered a career change?",
	"This too shall pass. Probably.",
	"Remember: it's just computers all the way down.",
	"Tip: alerts can't wake you if you never sleep.",
	"Pro move: blame the network.",
}

var partyColors = []lipgloss.Color{
	lipgloss.Color("196"), // red
	lipgloss.Color("208"), // orange
	lipgloss.Color("226"), // yellow
	lipgloss.Color("46"),  // green
	lipgloss.Color("21"),  // blue
	lipgloss.Color("201"), // magenta
}

func swallowKey() tea.Msg { return nil }

const cheatTimeout = 3 * time.Second

func (a *App) checkCheatCode(msg tea.KeyMsg) tea.Cmd {
	now := time.Now()
	if !a.cheatLastKey.IsZero() && now.Sub(a.cheatLastKey) > cheatTimeout {
		a.cheatBuf = ""
	}
	a.cheatLastKey = now

	switch msg.Type {
	case tea.KeyUp:
		a.cheatBuf += string(cheatUp)
	case tea.KeyDown:
		a.cheatBuf += string(cheatDown)
	case tea.KeyLeft:
		a.cheatBuf += string(cheatLeft)
	case tea.KeyRight:
		a.cheatBuf += string(cheatRight)
	default:
		k := msg.String()
		if len(k) == 1 && k[0] >= 'a' && k[0] <= 'z' {
			a.cheatBuf += k
		} else {
			return nil
		}
	}
	if len(a.cheatBuf) > cheatBufMax {
		a.cheatBuf = a.cheatBuf[len(a.cheatBuf)-cheatBufMax:]
	}

	switch {
	case strings.HasSuffix(a.cheatBuf, konamiCode) || strings.HasSuffix(a.cheatBuf, "bpdparty"):
		a.partyMode = !a.partyMode
		a.cheatBuf = ""
		if a.partyMode {
			a.status.setMessage(styleCheatActive.Render("PARTY MODE"))
			return a.partyTick()
		}
		a.status.setMessage(styleSuccess.Render("Party's over"))
		return swallowKey
	case strings.HasSuffix(a.cheatBuf, "bpdcruise"):
		a.autoAck = !a.autoAck
		a.cheatBuf = ""
		if a.autoAck {
			if a.scope != pd.ScopeMine {
				a.status.setMessage(styleCheatActive.Render("CRUISE CONTROL ENGAGED (paused outside Mine view)"))
				return swallowKey
			}
			a.status.setMessage(styleCheatActive.Render("CRUISE CONTROL ENGAGED"))
			return a.autoAction()
		}
		a.status.setMessage(styleSuccess.Render("Cruise control disengaged"))
		return swallowKey
	case strings.HasSuffix(a.cheatBuf, "bpdwoosah"):
		a.zenMode = true
		a.cheatBuf = ""
		a.status.setMessage(styleZen.Render("inhale... exhale..."))
		return tea.Tick(5*time.Second, func(time.Time) tea.Msg { return zenExpiredMsg{} })
	case strings.HasSuffix(a.cheatBuf, "bpdrage"):
		a.cheatBuf = ""
		a.status.setMessage(styleCheatActive.Render("(╯°□°)╯︵ ┻━┻"))
		return swallowKey
	case strings.HasSuffix(a.cheatBuf, "bpdcalm"):
		a.cheatBuf = ""
		a.status.setMessage(styleSuccess.Render("┬─┬ノ( º _ ºノ)"))
		return swallowKey
	case strings.HasSuffix(a.cheatBuf, "bpdcoffee"):
		a.coffeeBreak = !a.coffeeBreak
		a.cheatBuf = ""
		if a.coffeeBreak {
			userID, _ := a.backupOnCallUserID()
			if userID == "" {
				a.coffeeBreak = false
				a.status.setMessage(styleError.Render("Cannot enter break mode: no backup on-call user found"))
				return swallowKey
			}
			a.status.setMessage(styleCoffee.Render("Break mode ON — alerts will be pushed to backup"))
			return a.breakModePush()
		}
		a.status.setMessage(styleSuccess.Render("Break mode OFF"))
		return swallowKey
	case strings.HasSuffix(a.cheatBuf, "bpdfine"):
		a.cheatBuf = ""
		a.fineMode = true
		fireH := a.height - 2
		if fireH < 5 {
			fireH = 5
		}
		a.fire = newFireGrid(a.width, fireH)
		for i := 0; i < fireH; i++ {
			a.fire.step()
		}
		return tea.Batch(
			a.fireTick(),
			tea.Tick(5*time.Second, func(time.Time) tea.Msg { return fireExpiredMsg{} }),
		)
	case strings.HasSuffix(a.cheatBuf, "bpdshrug"):
		a.cheatBuf = ""
		a.status.setMessage(styleHelp.Render(`¯\_(ツ)_/¯`))
		return swallowKey
	case strings.HasSuffix(a.cheatBuf, "bpdmeh"):
		a.worseName = !a.worseName
		a.cheatBuf = ""
		return swallowKey
	case strings.HasSuffix(a.cheatBuf, "bpdmonday"):
		a.mondayMode = !a.mondayMode
		a.cheatBuf = ""
		if a.mondayMode {
			a.mondayIdx = rand.Intn(len(mondayQuips))
			a.status.setMessage(styleCheatActive.Render("Monday mode engaged"))
		} else {
			a.status.setMessage(styleSuccess.Render("Monday mode disengaged"))
		}
		return swallowKey
	case strings.HasSuffix(a.cheatBuf, "bpdhelp"):
		a.cheatBuf = ""
		tip := sarcasticHelp[rand.Intn(len(sarcasticHelp))]
		a.status.setMessage(styleZen.Render(tip))
		return swallowKey
	}

	if a.isPartialCheatCode() {
		return swallowKey
	}
	return nil
}

func (a *App) isPartialCheatCode() bool {
	for _, code := range textCheatCodes {
		for prefixLen := len(cheatPrefix); prefixLen < len(code); prefixLen++ {
			if strings.HasSuffix(a.cheatBuf, code[:prefixLen]) {
				return true
			}
		}
	}
	return false
}

// cruiseActive reports whether cruise control may auto-ack right now: only in
// the Mine view, and only when the displayed list was fetched for Mine, so
// other people's incidents are never acknowledged.
func (a *App) cruiseActive() bool {
	return a.autoAck && a.scope == pd.ScopeMine && a.listScope == pd.ScopeMine
}

func (a *App) cruiseBadge() string {
	switch {
	case !a.autoAck:
		return ""
	case a.scope != pd.ScopeMine:
		return "[CRUISE CTRL: PAUSED]"
	default:
		return "[CRUISE CTRL]"
	}
}

func (a *App) autoAction() tea.Cmd {
	if a.cruiseActive() {
		ids := a.list.triggeredIDs()
		if len(ids) > 0 {
			return a.acknowledge(ids)
		}
	}
	return nil
}

func (a *App) partyTick() tea.Cmd {
	return tea.Tick(150*time.Millisecond, func(time.Time) tea.Msg { return partyTickMsg{} })
}

func (a *App) fireTick() tea.Cmd {
	return tea.Tick(80*time.Millisecond, func(time.Time) tea.Msg { return fireTickMsg{} })
}

func (a *App) renderPartyTitle() string {
	title := "betterpd"
	var b strings.Builder
	for i, ch := range title {
		wave := math.Sin(float64(a.partyColorIdx)/3.0 - float64(i)*0.8)
		if wave > 0 {
			ch = unicode.ToUpper(ch)
		}
		ci := (a.partyColorIdx - i) % len(partyColors)
		if ci < 0 {
			ci += len(partyColors)
		}
		c := partyColors[ci]
		b.WriteString(lipgloss.NewStyle().Bold(true).Foreground(c).Render(string(ch)))
	}
	return b.String()
}

var isWSL = sync.OnceValue(func() bool {
	data, err := os.ReadFile("/proc/version")
	if err != nil {
		return false
	}
	lower := strings.ToLower(string(data))
	return strings.Contains(lower, "microsoft") || strings.Contains(lower, "wsl")
})

func openBrowser(url string) tea.Cmd {
	var c *exec.Cmd
	switch {
	case isWSL():
		// cmd.exe /C start launches the browser and returns immediately; it
		// needs no interactive I/O. Discard its stdio to suppress the "UNC
		// paths are not supported" notice it prints when WSL's interop
		// layer can't map our \\wsl.localhost\... cwd to a Windows path.
		c = exec.Command("cmd.exe", "/C", "start", strings.ReplaceAll(url, "&", "^&"))
		c.Stdout = io.Discard
		c.Stderr = io.Discard
	case runtime.GOOS == "darwin":
		c = exec.Command("open", url)
	case runtime.GOOS == "windows":
		c = exec.Command("cmd", "/C", "start", url)
	default:
		c = exec.Command("xdg-open", url)
	}
	return tea.ExecProcess(c, func(err error) tea.Msg {
		return nil
	})
}
