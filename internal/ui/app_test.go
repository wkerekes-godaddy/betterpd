package ui

import (
	"testing"
	"time"

	"betterpd/internal/pd"
)

func cruiseApp(scope, listScope pd.Scope) *App {
	a := &App{list: newIncidentList(), autoAck: true, scope: scope, listScope: listScope}
	a.list.setIncidents([]pd.Incident{{ID: "I1", Status: "triggered"}})
	return a
}

func TestAutoAction_AcksInMine(t *testing.T) {
	a := cruiseApp(pd.ScopeMine, pd.ScopeMine)
	if a.autoAction() == nil {
		t.Error("expected cruise control to ack triggered incidents in Mine view")
	}
}

func TestAutoAction_PausedOutsideMine(t *testing.T) {
	for _, s := range []pd.Scope{pd.ScopeTeam, pd.ScopeAll} {
		a := cruiseApp(s, s)
		if a.autoAction() != nil {
			t.Errorf("scope %v: cruise control must not ack outside Mine view", s)
		}
	}
}

func TestAutoAction_SkipsWhenListFromOtherScope(t *testing.T) {
	a := cruiseApp(pd.ScopeMine, pd.ScopeAll)
	if a.autoAction() != nil {
		t.Error("cruise control must not ack a list fetched for another scope")
	}
}

func TestFetched_IgnoresResultForOtherScope(t *testing.T) {
	a := &App{list: newIncidentList(), autoAck: true, scope: pd.ScopeMine, snoozed: map[string]time.Time{}}
	_, cmd := a.Update(incidentsFetchedMsg{
		scope:     pd.ScopeAll,
		incidents: []pd.Incident{{ID: "I1", Status: "triggered"}},
	})
	if ids := a.list.triggeredIDs(); len(ids) != 0 {
		t.Errorf("stale All-scope result replaced the Mine list: %v", ids)
	}
	if a.listScope != pd.ScopeMine {
		t.Errorf("listScope = %v, want %v", a.listScope, pd.ScopeMine)
	}
	if cmd != nil {
		t.Error("stale All-scope result must not trigger any action")
	}
}

func TestFetched_RecordsListScope(t *testing.T) {
	a := &App{list: newIncidentList(), scope: pd.ScopeTeam, snoozed: map[string]time.Time{}}
	a.Update(incidentsFetchedMsg{
		scope:     pd.ScopeTeam,
		incidents: []pd.Incident{{ID: "I1", Status: "triggered"}},
	})
	if a.listScope != pd.ScopeTeam {
		t.Errorf("listScope = %v, want %v", a.listScope, pd.ScopeTeam)
	}
}

func TestCruiseBadge_ShowsPausedOutsideMine(t *testing.T) {
	a := &App{autoAck: true, scope: pd.ScopeTeam}
	if got := a.cruiseBadge(); got != "[CRUISE CTRL: PAUSED]" {
		t.Errorf("team view badge = %q", got)
	}
	a.scope = pd.ScopeMine
	if got := a.cruiseBadge(); got != "[CRUISE CTRL]" {
		t.Errorf("mine view badge = %q", got)
	}
	a.autoAck = false
	if got := a.cruiseBadge(); got != "" {
		t.Errorf("disengaged badge = %q, want empty", got)
	}
}
