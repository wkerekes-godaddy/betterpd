# Team Alerts via Escalation Policies + Cruise Control Guard Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make scope `2` show open incidents on the `_ops`/`_support` escalation policies you're on when no `services` are configured. Make cruise control (`bpdcruise`) auto-ack only in the Mine view.

**Architecture:** The `pd.Client` gets `FindTeamEPIDs` and `SetEPIDs`, following the existing `FindServiceIDs` and `SetServiceIDs` pattern. They're wired from `main.go` only when `cfg.Services` is empty. `ListIncidents(ScopeTeam)` uses `services` if any are set. Otherwise it fetches all open incidents and keeps those whose `escalation_policy.id` is one of yours. The team-membership fallback goes away. In the UI, `incidentsFetchedMsg` carries the scope it was fetched for. `App.listScope` records which scope the list holds. `autoAction` acks only when both the current scope and the list's scope are Mine.

**Tech Stack:** Go 1.24, `github.com/PagerDuty/go-pagerduty`, Bubble Tea, `net/http/httptest`.

**Spec:** No spec doc. Requirements come from the conversation and are copied into Global Constraints. Base: `origin/master` @ `df87158`.

**Root cause (verified against the live API):** You have no `services` configured, so scope 2 falls back to `team_ids` from your PD teams (SysAdmins). EPs `_ops` (PPB0B12) and `_support` (P19HE7E) have `teams: []`, so that filter never matches.

## Global Constraints

- EP names are matched **exactly and case-sensitively** against the hardcoded `[]string{"_ops", "_support"}`. Don't use prefix, suffix, or substring matching. `_ops_test` (PMNZ7E8), `Ops eSLA`, and `Support eSLA` must not match. Don't add a config key.
- Only EPs from `GET /escalation_policies?user_ids[]=<user_id>` count.
- Scope 2 precedence: configured `services` first, then `_ops`/`_support` EPs, then empty. Never fall through to an unfiltered query, and never use team membership.
- EP filtering happens client-side on `incident.escalation_policy.id`.
- Scope 2 status-bar label: `My Teams Alerts`.
- Cruise control behavior:
  - It stays engaged across scope switches.
  - It auto-acks only when the current scope **and** the scope of the displayed list are Mine.
  - While paused, the header shows `[CRUISE CTRL: PAUSED]` instead of `[CRUISE CTRL]`.
- `default_scope = "team"`, the `services` config, and the `1`/`2`/`3` keys are unchanged.
- An EP lookup failure is a startup **warning**, matching the services lookup in `cmd/betterpd/main.go:131`. It isn't fatal.

## Review Focus

1. **In-flight fetch from another scope.** If you switch from `3` to `1` while an "all" fetch is pending, that result must not be auto-acked. Test: `TestAutoAction_SkipsWhenListFromOtherScope` (Task 2).
2. **Engaging `bpdcruise` while in view 2/3.** It must not ack anything, and the header must show PAUSED. Tests: `TestAutoAction_PausedOutsideMine` and `TestHeader_ShowsCruisePausedOutsideMine` (Task 2).
3. **User on neither EP and no `services`.** Scope 2 must be empty and the incidents endpoint must not be called. Test: `TestListIncidents_TeamScopeNoEPs_ReturnsEmptyWithoutFetching` (Task 1).
4. **Similarly named EPs.** Test: `TestFindTeamEPIDs_ExactNameMatch` (Task 1).
5. **More than 100 open incidents, or an incident without `escalation_policy`.** The filter must hold across every page and must not panic. Test: `TestListIncidents_TeamScopeFiltersByEP` (Task 1).

(Known limit, accepted: EP membership is resolved once at startup.)

---

### Task 1: Scope 2 falls back to `_ops`/`_support` escalation policies

**Files:**
- Modify: `internal/pd/client.go`:
  - `Client` struct: add `epIDs`, remove `teamIDs`
  - `NewClient`: remove the `user.Teams` loop; keep `Includes` only if something else needs it
  - `ListIncidents`
  - Add `FindTeamEPIDs` and `SetEPIDs` next to `FindServiceIDs` (~line 244)
- Modify: `cmd/betterpd/main.go:127-136`
- Create: `internal/pd/client_test.go`

**Interfaces:**
- Consumes: `pagerduty.ListEscalationPoliciesOptions{UserIDs, Limit, Offset}`, `ListEscalationPoliciesWithContext`, `pagerduty.Incident.EscalationPolicy.ID`, `pagerduty.WithAPIEndpoint`.
- Produces:
  - `var teamEPNames = []string{"_ops", "_support"}`
  - `func (c *Client) FindTeamEPIDs(ctx context.Context) ([]string, error)`
  - `func (c *Client) SetEPIDs(ids []string)`
  - `ListIncidents(ctx, ScopeTeam)`: same signature, new fallback.

- [ ] **Step 1: Write the failing tests in `internal/pd/client_test.go`**

Build clients in-package as `&Client{api: pagerduty.NewClient("t", pagerduty.WithAPIEndpoint(srv.URL)), userID: "U1"}`. The `httptest` handler serves:
- `/escalation_policies`: assert `r.URL.Query()["user_ids[]"] == ["U1"]`
- `/incidents`: page chosen by `offset/100`; count hits

```go
func TestFindTeamEPIDs_ExactNameMatch(t *testing.T) {
	// EPs: PPB0B12 "_ops", PMNZ7E8 "_ops_test", P19HE7E "_support", PQF2BGG "Ops eSLA"; more:false
	// assert ids == []string{"PPB0B12", "P19HE7E"}, err == nil
}
func TestFindTeamEPIDs_ErrorIsWrapped(t *testing.T) {
	// /escalation_policies → 500; assert strings.Contains(err.Error(), "escalation policies")
}
func TestListIncidents_TeamScopeFiltersByEP(t *testing.T) {
	// c.SetEPIDs([]string{"PPB0B12", "P19HE7E"})
	// page 0 (more:true): I1 ep PPB0B12, I2 ep PQF2BGG, I3 no escalation_policy
	// page 1 (more:false): I4 ep P19HE7E
	// assert IDs == ["I1", "I4"]
}
func TestListIncidents_TeamScopeServicesTakePrecedence(t *testing.T) {
	// c.SetServiceIDs([]string{"S1"}); c.SetEPIDs([]string{"PPB0B12"})
	// assert request had service_ids[]=S1 and the returned incident with ep PQF2BGG is NOT filtered out
}
func TestListIncidents_TeamScopeNoEPs_ReturnsEmptyWithoutFetching(t *testing.T) {
	// no services, no EPs → len(got) == 0, err == nil, incident hits == 0
}
```

- [ ] **Step 2: Confirm the tests fail**

Run: `go test ./internal/pd/ -v`
Expected: compile errors for `FindTeamEPIDs`, `SetEPIDs`, `epIDs`.

- [ ] **Step 3: Implement**

- `FindTeamEPIDs`: page with `UserIDs: []string{c.userID}, Limit: 100`, advancing `Offset` while `More` is true. Collect the IDs whose `Name` exactly equals an entry in `teamEPNames`. Wrap errors as `fmt.Errorf("fetching escalation policies: %w", err)`.
- `ListIncidents`, `case ScopeTeam`:
  - If `len(c.serviceIDs) > 0`, set `opts.ServiceIDs` (unchanged).
  - Else if `len(c.epIDs) == 0`, return `nil, nil`.
  - Else leave server-side filters unset and drop any incident whose `EscalationPolicy.ID` isn't in a `map[string]bool` of `c.epIDs`.
- `main.go`: add an `else` branch to `if len(cfg.Services) > 0`. Call `FindTeamEPIDs` with the same 10s timeout. On error, print `Warning: could not look up escalation policies: %v` to stderr. Otherwise call `client.SetEPIDs(ids)`.

- [ ] **Step 4: Confirm the tests pass**

Run: `go test ./internal/pd/ -v && go vet ./...`
Expected: 5 PASS and vet is clean.

- [ ] **Step 5: Commit**

```bash
git add internal/pd cmd/betterpd/main.go
git commit -m "fix: scope 2 falls back to _ops/_support escalation policies

Co-authored-by: Copilot <223556219+Copilot@users.noreply.github.com>"
```

---

### Task 2: Cruise control only auto-acks in the Mine view

**Files:**
- Modify: `internal/ui/app.go`:
  - `incidentsFetchedMsg` (:34)
  - `App` struct (:106)
  - the `incidentsFetchedMsg` handler (:173-188)
  - header (:500)
  - `bpdcruise` engage message (:832-836)
  - `fetchIncidents` (:554)
  - `autoAction` (:925)
- Create: `internal/ui/app_test.go`

**Interfaces:**
- Consumes: `pd.ScopeMine`, `newIncidentList()`, `(*incidentList).setIncidents`, `triggeredIDs()`.
- Produces:
  - `incidentsFetchedMsg.scope pd.Scope`
  - `App.listScope pd.Scope`: set to `msg.scope` only on a successful fetch.
  - `func (a *App) cruiseActive() bool`: returns `a.autoAck && a.scope == pd.ScopeMine && a.listScope == pd.ScopeMine`.

- [ ] **Step 1: Write the failing tests in `internal/ui/app_test.go`**

Build `a := &App{list: newIncidentList(), autoAck: true}` and call `a.list.setIncidents([]pd.Incident{{ID: "I1", Status: "triggered"}})`. Don't execute the returned cmd: a non-nil cmd means the incident would be acked.

```go
func TestAutoAction_AcksInMine(t *testing.T)                { /* scope=Mine, listScope=Mine → autoAction() != nil */ }
func TestAutoAction_PausedOutsideMine(t *testing.T)         { /* for Team and All: scope=listScope=X → autoAction() == nil */ }
func TestAutoAction_SkipsWhenListFromOtherScope(t *testing.T) { /* scope=Mine, listScope=All → nil */ }
func TestFetched_RecordsListScope(t *testing.T) {
	// a.scope=Mine; a.Update(incidentsFetchedMsg{scope: pd.ScopeAll, incidents: ...}) → a.listScope == pd.ScopeAll and returned cmd does not ack
}
func TestHeader_ShowsCruisePausedOutsideMine(t *testing.T) {
	// autoAck=true, scope=Team → rendered header contains "[CRUISE CTRL: PAUSED]"; scope=Mine → contains "[CRUISE CTRL]" and not "PAUSED"
}
```

To test the header, find the function that renders the header near line 500 and call it, or call `View()` with `width`/`height` set. Pick whichever works without network access.

- [ ] **Step 2: Confirm the tests fail**

Run: `go test ./internal/ui/ -v`
Expected: compile errors for `scope` and `listScope`.

- [ ] **Step 3: Implement**

- `fetchIncidents` sets `scope: scope` on the message.
- The handler sets `a.listScope = msg.scope` alongside `setIncidents`.
- `autoAction` returns nil unless `a.cruiseActive()`.
- In the header, use `[CRUISE CTRL: PAUSED]` (same `styleCheatActive`) when `a.autoAck && a.scope != pd.ScopeMine`.
- In the engage branch, if `a.scope != pd.ScopeMine`, use the message `CRUISE CONTROL ENGAGED (paused outside Mine view)` and return `swallowKey` without calling `autoAction`.

- [ ] **Step 4: Confirm the tests pass**

Run: `go test ./... && go vet ./...`
Expected: all PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/ui
git commit -m "fix: cruise control only auto-acks in Mine view

Co-authored-by: Copilot <223556219+Copilot@users.noreply.github.com>"
```

---

### Task 3: Relabel scope 2 "My Teams Alerts" and update the docs

**Files:**
- Modify: `internal/pd/types.go:18`, `internal/ui/keys.go:41`, `internal/ui/help.go:26`
- Modify: `cmd/betterpd/main.go:49,62`, `internal/config/config.go:113`
- Modify: `README.md:77,98-102`, `config.toml.example:17-23`, `CHANGELOG.md` (top)

- [ ] **Step 1: Update the copy (exact text)**
  - `Scope.String()` ScopeTeam → `"My Teams Alerts"`
  - keys.go Scope2 help → `"team alerts"`
  - help.go → `{"1/2/3", "Scope: mine/team/all"}`
  - main.go usage → `1/2/3                 Switch scope: mine / team alerts / all`; config comment → `# mine, team, or all`
  - config.go setup line → `  2) team - services you configure, or your _ops/_support escalation policies`
  - README row → `` `1`/`2`/`3` | Switch scope: mine / team alerts / all ``
  - README and config.toml.example `services` comment: replace "falls back to filtering by your PagerDuty team memberships" with `If omitted, scope 2 shows incidents on the _ops and _support escalation policies you're on.`
  - README: add a line to the cruise control docs, if any exist: `Cruise control only auto-acks in the Mine view (1); it pauses in team/all views.`
  - CHANGELOG: new top section `## Unreleased` containing:
    - `- Scope 2 renamed "My Teams Alerts"; without configured services it shows your _ops/_support escalation policies instead of team memberships`
    - `- Cruise control now only auto-acks in the Mine view`

- [ ] **Step 2: Build and test**

Run: `make build && go test ./...`
Expected: success.

- [ ] **Step 3: Check against the live API**

Run `bin/betterpd`.
- Press `2`: the status bar shows `[My Teams Alerts] N incidents`, and every incident's EP is `_ops` or `_support`.
- Type `bpdcruise` while in `2`: the header shows `[CRUISE CTRL: PAUSED]` and nothing is acked.
- Press `1`: the header shows `[CRUISE CTRL]`.
- Type `bpdcruise` again to disengage.

- [ ] **Step 4: Commit**

```bash
git add internal cmd README.md config.toml.example CHANGELOG.md
git commit -m "docs: rename scope 2 to My Teams Alerts; document cruise control scope

Co-authored-by: Copilot <223556219+Copilot@users.noreply.github.com>"
```
