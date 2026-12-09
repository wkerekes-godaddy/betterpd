package pd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/PagerDuty/go-pagerduty"
)

const pdAPIEndpoint = "https://api.pagerduty.com"

type Client struct {
	api        *pagerduty.Client
	userID     string
	email      string
	serviceIDs []string
	epIDs      []string
	orgName    string
}

func NewClient(token string, userID string, userEmail string, opts ...pagerduty.ClientOptions) (*Client, error) {
	api := pagerduty.NewClient(token, opts...)
	c := &Client{api: api, email: userEmail}

	if userID == "" {
		return nil, fmt.Errorf("no user_id configured. Run 'betterpd --config' to set up")
	}
	c.userID = userID

	ctx := context.Background()
	user, err := api.GetUserWithContext(ctx, userID, pagerduty.GetUserOptions{})
	if err != nil {
		return nil, fmt.Errorf("fetching user %s: %w", userID, err)
	}

	// Always trust the email PagerDuty has on file for this user_id over
	// any manually-configured value: PagerDuty rejects the "From" header
	// on incident actions with "Requester User Not Found" (1008) if it
	// doesn't exactly match a real user's registered email.
	if user.Email != "" {
		c.email = user.Email
	}
	c.orgName = subdomainFromURL(user.HTMLURL)

	return c, nil
}

// OrgName returns the PagerDuty account subdomain (e.g. "acme" from
// acme.pagerduty.com), derived from the current user's HTML URL.
func (c *Client) OrgName() string {
	return c.orgName
}

func subdomainFromURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	host := strings.TrimSuffix(u.Hostname(), ".pagerduty.com")
	if host == u.Hostname() {
		return ""
	}
	return host
}

func (c *Client) ListIncidents(ctx context.Context, scope Scope) ([]Incident, error) {
	opts := pagerduty.ListIncidentsOptions{
		Statuses: []string{"triggered", "acknowledged"},
		SortBy:   "created_at:desc",
	}

	// keep, when non-nil, restricts results to incidents on these
	// escalation policies (filtered client-side).
	var keep map[string]bool

	switch scope {
	case ScopeMine:
		opts.UserIDs = []string{c.userID}
	case ScopeTeam:
		if len(c.serviceIDs) > 0 {
			opts.ServiceIDs = c.serviceIDs
		} else if len(c.epIDs) > 0 {
			keep = make(map[string]bool, len(c.epIDs))
			for _, id := range c.epIDs {
				keep[id] = true
			}
		} else {
			// Nothing to filter by: return empty rather than an
			// unfiltered (all incidents) query.
			return nil, nil
		}
	case ScopeAll:
		// no filter
	}

	var all []Incident
	opts.Offset = 0
	opts.Limit = 100

	for {
		resp, err := c.api.ListIncidentsWithContext(ctx, opts)
		if err != nil {
			return nil, fmt.Errorf("listing incidents: %w", err)
		}

		for _, inc := range resp.Incidents {
			if keep != nil && !keep[inc.EscalationPolicy.ID] {
				continue
			}
			all = append(all, convertIncident(inc))
		}

		if !resp.More {
			break
		}
		opts.Offset += opts.Limit
	}

	return all, nil
}

func (c *Client) Acknowledge(ctx context.Context, ids []string) error {
	return c.manageIncidents(ctx, ids, "acknowledged")
}

func (c *Client) Resolve(ctx context.Context, ids []string) error {
	return c.manageIncidents(ctx, ids, "resolved")
}

func (c *Client) Snooze(ctx context.Context, id string, duration time.Duration) error {
	err := c.doSnooze(ctx, id, duration)
	if err == nil {
		return nil
	}

	// PagerDuty only allows snoozing triggered incidents. If the incident is
	// acknowledged, re-trigger it first so the snooze can proceed.
	if err := c.manageIncident(ctx, id, "triggered"); err != nil {
		return fmt.Errorf("re-triggering incident for snooze: %w", err)
	}

	if err := c.doSnooze(ctx, id, duration); err != nil {
		return fmt.Errorf("snoozing incident: %w", err)
	}
	return nil
}

// doSnooze calls the PagerDuty snooze API directly because the go-pagerduty
// library's SnoozeIncidentWithContext omits the required From header.
func (c *Client) doSnooze(ctx context.Context, id string, duration time.Duration) error {
	body, err := json.Marshal(map[string]uint{"duration": uint(duration.Seconds())})
	if err != nil {
		return fmt.Errorf("marshaling snooze payload: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		pdAPIEndpoint+"/incidents/"+id+"/snooze", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("building snooze request: %w", err)
	}
	req.Header.Set("From", c.email)

	resp, err := c.api.Do(req, true)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("snooze API returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func (c *Client) Reassign(ctx context.Context, ids []string, userID string) error {
	var incidents []pagerduty.ManageIncidentsOptions
	for _, id := range ids {
		incidents = append(incidents, pagerduty.ManageIncidentsOptions{
			ID:   id,
			Type: "incident_reference",
			Assignments: []pagerduty.Assignee{
				{
					Assignee: pagerduty.APIObject{
						ID:   userID,
						Type: "user_reference",
					},
				},
			},
		})
	}
	_, err := c.api.ManageIncidentsWithContext(ctx, c.email, incidents)
	if err != nil {
		return fmt.Errorf("reassigning incidents: %w", err)
	}
	return nil
}

func (c *Client) manageIncident(ctx context.Context, id string, status string) error {
	incidents := []pagerduty.ManageIncidentsOptions{
		{ID: id, Status: status, Type: "incident_reference"},
	}
	_, err := c.api.ManageIncidentsWithContext(ctx, c.email, incidents)
	if err != nil {
		return fmt.Errorf("managing incident (%s): %w", status, err)
	}
	return nil
}

func (c *Client) manageIncidents(ctx context.Context, ids []string, status string) error {
	var incidents []pagerduty.ManageIncidentsOptions
	for _, id := range ids {
		incidents = append(incidents, pagerduty.ManageIncidentsOptions{
			ID:     id,
			Status: status,
			Type:   "incident_reference",
		})
	}

	_, err := c.api.ManageIncidentsWithContext(ctx, c.email, incidents)
	if err != nil {
		return fmt.Errorf("managing incidents (%s): %w", status, err)
	}
	return nil
}

func (c *Client) FindScheduleIDs(ctx context.Context, names []string) (map[string]string, error) {
	result := make(map[string]string)
	for _, name := range names {
		resp, err := c.api.ListSchedulesWithContext(ctx, pagerduty.ListSchedulesOptions{
			Query: name,
			Limit: 1,
		})
		if err != nil {
			return nil, fmt.Errorf("searching schedules for %q: %w", name, err)
		}
		for _, s := range resp.Schedules {
			if strings.Contains(s.Name, name) {
				result[s.Name] = s.ID
				break
			}
		}
	}
	return result, nil
}

func (c *Client) FindServiceIDs(ctx context.Context, names []string) ([]string, error) {
	var ids []string
	for _, name := range names {
		resp, err := c.api.ListServicesWithContext(ctx, pagerduty.ListServiceOptions{
			Query: name,
			Limit: 1,
		})
		if err != nil {
			return nil, fmt.Errorf("searching services for %q: %w", name, err)
		}
		for _, s := range resp.Services {
			if strings.Contains(s.Name, name) {
				ids = append(ids, s.ID)
				break
			}
		}
	}
	return ids, nil
}

func (c *Client) SetServiceIDs(ids []string) {
	c.serviceIDs = ids
}

// teamEPNames are the escalation policies (matched by exact name) that make
// up the team view when no services are configured.
var teamEPNames = []string{"_ops", "_support"}

// FindTeamEPIDs returns the IDs of the escalation policies the user is on
// whose name exactly matches one of teamEPNames.
func (c *Client) FindTeamEPIDs(ctx context.Context) ([]string, error) {
	opts := pagerduty.ListEscalationPoliciesOptions{
		UserIDs: []string{c.userID},
		Limit:   100,
	}
	var ids []string
	for {
		resp, err := c.api.ListEscalationPoliciesWithContext(ctx, opts)
		if err != nil {
			return nil, fmt.Errorf("fetching escalation policies: %w", err)
		}
		for _, ep := range resp.EscalationPolicies {
			for _, name := range teamEPNames {
				if ep.Name == name {
					ids = append(ids, ep.ID)
					break
				}
			}
		}
		if !resp.More {
			break
		}
		opts.Offset += opts.Limit
	}
	return ids, nil
}

func (c *Client) SetEPIDs(ids []string) {
	c.epIDs = ids
}

func (c *Client) ListOnCall(ctx context.Context, scheduleIDs []string) ([]OnCallEntry, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	resp, err := c.api.ListOnCallsWithContext(ctx, pagerduty.ListOnCallOptions{
		ScheduleIDs: scheduleIDs,
		Since:       now,
		Until:       now,
		Earliest:    true,
	})
	if err != nil {
		return nil, fmt.Errorf("listing on-calls: %w", err)
	}

	seen := make(map[string]bool)
	var entries []OnCallEntry
	for _, oc := range resp.OnCalls {
		if seen[oc.Schedule.ID] {
			continue
		}
		seen[oc.Schedule.ID] = true
		entry := OnCallEntry{
			ScheduleName: oc.Schedule.Summary,
			UserName:     oc.User.Summary,
			UserID:       oc.User.ID,
		}
		if oc.End != "" {
			if t, err := time.Parse(time.RFC3339, oc.End); err == nil {
				entry.EndTime = t
			}
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func (c *Client) GetRenderedSchedule(ctx context.Context, scheduleID string, since, until time.Time) ([]ScheduleEntry, error) {
	sched, err := c.api.GetScheduleWithContext(ctx, scheduleID, pagerduty.GetScheduleOptions{
		Since: since.UTC().Format(time.RFC3339),
		Until: until.UTC().Format(time.RFC3339),
	})
	if err != nil {
		return nil, fmt.Errorf("getting schedule %s: %w", scheduleID, err)
	}

	var entries []ScheduleEntry
	for _, e := range sched.FinalSchedule.RenderedScheduleEntries {
		entry := ScheduleEntry{
			UserID:   e.User.ID,
			UserName: e.User.Summary,
		}
		if t, err := time.Parse(time.RFC3339, e.Start); err == nil {
			entry.Start = t
		}
		if t, err := time.Parse(time.RFC3339, e.End); err == nil {
			entry.End = t
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func (c *Client) ListScheduleOverrides(ctx context.Context, scheduleID string, since, until time.Time) ([]ScheduleOverride, error) {
	resp, err := c.api.ListOverridesWithContext(ctx, scheduleID, pagerduty.ListOverridesOptions{
		Since: since.UTC().Format(time.RFC3339),
		Until: until.UTC().Format(time.RFC3339),
	})
	if err != nil {
		return nil, fmt.Errorf("listing overrides for schedule %s: %w", scheduleID, err)
	}

	var overrides []ScheduleOverride
	for _, o := range resp.Overrides {
		ov := ScheduleOverride{
			ID:       o.ID,
			UserID:   o.User.ID,
			UserName: o.User.Summary,
		}
		if t, err := time.Parse(time.RFC3339, o.Start); err == nil {
			ov.Start = t
		}
		if t, err := time.Parse(time.RFC3339, o.End); err == nil {
			ov.End = t
		}
		overrides = append(overrides, ov)
	}
	return overrides, nil
}

func (c *Client) ListScheduleAuditRecords(ctx context.Context, since time.Time) ([]ScheduleAuditRecord, error) {
	resp, err := c.api.ListAuditRecords(ctx, pagerduty.ListAuditRecordsOptions{
		Since:              since.UTC().Format(time.RFC3339),
		RootResourcesTypes: []string{"schedules"},
		Limit:              100,
	})
	if err != nil {
		// Audit API may not be available on all plans — degrade gracefully
		return nil, nil
	}

	var records []ScheduleAuditRecord
	for _, r := range resp.Records {
		rec := ScheduleAuditRecord{
			Action:       r.Action,
			ScheduleID:   r.RootResource.ID,
			ScheduleName: r.RootResource.Summary,
		}
		if len(r.Actors) > 0 {
			rec.ActorName = r.Actors[0].Summary
		}
		if t, err := time.Parse(time.RFC3339, r.ExecutionTime); err == nil {
			rec.ExecutionTime = t
		}
		records = append(records, rec)
	}
	return records, nil
}

func convertIncident(inc pagerduty.Incident) Incident {
	i := Incident{
		ID:      inc.ID,
		Number:  inc.IncidentNumber,
		Title:   inc.Title,
		Status:  inc.Status,
		Urgency: inc.Urgency,
		HTMLURL: inc.HTMLURL,
	}

	if inc.Service.Summary != "" {
		i.ServiceName = inc.Service.Summary
	}

	if len(inc.Assignments) > 0 {
		i.AssignedTo = inc.Assignments[0].Assignee.Summary
	}

	if t, err := time.Parse(time.RFC3339, inc.CreatedAt); err == nil {
		i.CreatedAt = t
	}

	// Note: SnoozedUntil is deliberately NOT derived from inc.PendingActions
	// here. PagerDuty represents a snooze as an acknowledge plus a scheduled
	// "unacknowledge" pending action, but many accounts also auto-schedule an
	// "unacknowledge" pending action on every plain acknowledge (an ack
	// timeout policy) — so that signal can't distinguish a real snooze from
	// an ordinary ack. Snooze state is tracked client-side instead; see App.

	return i
}
