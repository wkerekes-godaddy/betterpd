package pd

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/PagerDuty/go-pagerduty"
)

type fakePD struct {
	t             *testing.T
	epsJSON       string
	epsStatus     int
	incidentPages []string
	incidentHits  int
	lastIncidents *http.Request
}

func (f *fakePD) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/escalation_policies":
		if got := r.URL.Query()["user_ids[]"]; !reflect.DeepEqual(got, []string{"U1"}) {
			f.t.Errorf("escalation_policies user_ids[] = %v, want [U1]", got)
		}
		if f.epsStatus != 0 {
			w.WriteHeader(f.epsStatus)
			fmt.Fprint(w, `{"error":{"message":"boom"}}`)
			return
		}
		fmt.Fprint(w, f.epsJSON)
	case "/incidents":
		f.incidentHits++
		f.lastIncidents = r
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		page := offset / 100
		if page >= len(f.incidentPages) {
			f.t.Fatalf("unexpected incidents page %d", page)
		}
		fmt.Fprint(w, f.incidentPages[page])
	default:
		f.t.Errorf("unexpected request %s", r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}
}

func newFakeClient(t *testing.T, f *fakePD) *Client {
	t.Helper()
	f.t = t
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return &Client{
		api:    pagerduty.NewClient("tok", pagerduty.WithAPIEndpoint(srv.URL)),
		userID: "U1",
	}
}

func incidentIDs(incs []Incident) []string {
	ids := []string{}
	for _, i := range incs {
		ids = append(ids, i.ID)
	}
	return ids
}

func TestFindTeamEPIDs_ExactNameMatch(t *testing.T) {
	c := newFakeClient(t, &fakePD{epsJSON: `{"escalation_policies":[
		{"id":"PPB0B12","name":"_ops"},
		{"id":"PMNZ7E8","name":"_ops_test"},
		{"id":"P19HE7E","name":"_support"},
		{"id":"PQF2BGG","name":"Ops eSLA"},
		{"id":"PY9FS2U","name":"Support eSLA"}
	],"more":false}`})

	ids, err := c.FindTeamEPIDs(context.Background())
	if err != nil {
		t.Fatalf("FindTeamEPIDs: %v", err)
	}
	if want := []string{"PPB0B12", "P19HE7E"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("ids = %v, want %v", ids, want)
	}
}

func TestFindTeamEPIDs_ErrorIsWrapped(t *testing.T) {
	c := newFakeClient(t, &fakePD{epsStatus: http.StatusInternalServerError})

	_, err := c.FindTeamEPIDs(context.Background())
	if err == nil || !strings.Contains(err.Error(), "escalation policies") {
		t.Errorf("err = %v, want error mentioning escalation policies", err)
	}
}

func TestListIncidents_TeamScopeFiltersByEP(t *testing.T) {
	f := &fakePD{incidentPages: []string{
		`{"incidents":[
			{"id":"I1","escalation_policy":{"id":"PPB0B12"}},
			{"id":"I2","escalation_policy":{"id":"PQF2BGG"}},
			{"id":"I3"}
		],"more":true}`,
		`{"incidents":[
			{"id":"I4","escalation_policy":{"id":"P19HE7E"}}
		],"more":false}`,
	}}
	c := newFakeClient(t, f)
	c.SetEPIDs([]string{"PPB0B12", "P19HE7E"})

	got, err := c.ListIncidents(context.Background(), ScopeTeam)
	if err != nil {
		t.Fatalf("ListIncidents: %v", err)
	}
	if want := []string{"I1", "I4"}; !reflect.DeepEqual(incidentIDs(got), want) {
		t.Errorf("ids = %v, want %v", incidentIDs(got), want)
	}
}

func TestListIncidents_TeamScopeServicesTakePrecedence(t *testing.T) {
	f := &fakePD{incidentPages: []string{
		`{"incidents":[{"id":"I2","escalation_policy":{"id":"PQF2BGG"}}],"more":false}`,
	}}
	c := newFakeClient(t, f)
	c.SetServiceIDs([]string{"S1"})
	c.SetEPIDs([]string{"PPB0B12"})

	got, err := c.ListIncidents(context.Background(), ScopeTeam)
	if err != nil {
		t.Fatalf("ListIncidents: %v", err)
	}
	if svc := f.lastIncidents.URL.Query()["service_ids[]"]; !reflect.DeepEqual(svc, []string{"S1"}) {
		t.Errorf("service_ids[] = %v, want [S1]", svc)
	}
	if want := []string{"I2"}; !reflect.DeepEqual(incidentIDs(got), want) {
		t.Errorf("ids = %v, want %v", incidentIDs(got), want)
	}
}

func TestListIncidents_TeamScopeNoEPs_ReturnsEmptyWithoutFetching(t *testing.T) {
	f := &fakePD{}
	c := newFakeClient(t, f)

	got, err := c.ListIncidents(context.Background(), ScopeTeam)
	if err != nil {
		t.Fatalf("ListIncidents: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("got %d incidents, want 0", len(got))
	}
	if f.incidentHits != 0 {
		t.Errorf("incidents endpoint hit %d times, want 0", f.incidentHits)
	}
}
