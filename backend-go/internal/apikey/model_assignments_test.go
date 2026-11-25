package apikey

import (
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/JillVernus/cc-bridge/internal/database"
)

func TestModelAssignmentsPersistence(t *testing.T) {
	m := newOwnershipTestManager(t)
	exerciseModelAssignments(t, m)
}

// Run only against a disposable database; never against the application's database.
func TestModelAssignmentsPostgreSQL(t *testing.T) {
	url := os.Getenv("MODEL_ASSIGNMENT_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("isolated PostgreSQL test database not configured")
	}
	db, err := database.New(database.Config{Type: database.DialectPostgreSQL, URL: url})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := database.RunMigrations(db); err != nil {
		t.Fatal(err)
	}
	m, err := NewManagerWithDB(db)
	if err != nil {
		t.Fatal(err)
	}
	exerciseModelAssignments(t, m)
}

func exerciseModelAssignments(t *testing.T, m *Manager) {
	t.Helper()
	assignments := []ModelAssignment{{Pool: "responses", Model: "model-a", ChannelID: "provider-a"}}
	created, err := m.Create(&CreateAPIKeyRequest{Name: "assigned", ModelAssignments: assignments})
	if err != nil {
		t.Fatal(err)
	}
	check := func(got []ModelAssignment) {
		t.Helper()
		if !reflect.DeepEqual(got, assignments) {
			t.Fatalf("assignments = %+v, want %+v", got, assignments)
		}
	}
	check(created.ModelAssignments)
	got, err := m.GetByID(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	check(got.ModelAssignments)
	list, err := m.List(nil)
	if err != nil {
		t.Fatal(err)
	}
	check(list.Keys[0].ModelAssignments)
	check(m.Validate(created.Key).ModelAssignments)
	if err := m.RefreshCache(); err != nil {
		t.Fatal(err)
	}
	check(m.Validate(created.Key).ModelAssignments)
	// Exercise the uncached authentication query as well.
	m.mu.Lock()
	m.cache = make(map[string]*ValidatedKey)
	m.mu.Unlock()
	check(m.Validate(created.Key).ModelAssignments)
	rotated, err := m.Rotate(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	check(rotated.ModelAssignments)
	check(m.Validate(rotated.Key).ModelAssignments)
	assignments = []ModelAssignment{{Pool: "messages", Model: "model-b", ChannelID: "provider-b"}}
	updated, err := m.Update(created.ID, &UpdateAPIKeyRequest{ModelAssignments: &assignments})
	if err != nil {
		t.Fatal(err)
	}
	check(updated.ModelAssignments)
	check(m.Validate(rotated.Key).ModelAssignments)
	empty := []ModelAssignment{}
	updated, err = m.Update(created.ID, &UpdateAPIKeyRequest{ModelAssignments: &empty})
	if err != nil {
		t.Fatal(err)
	}
	if len(updated.ModelAssignments) != 0 || len(m.Validate(rotated.Key).ModelAssignments) != 0 {
		t.Fatal("clear did not clear database and cache")
	}
}

func TestModelAssignmentsValidation(t *testing.T) {
	for _, tc := range []struct {
		name              string
		assignments       []ModelAssignment
		channels          []string
		endpoints, models []string
	}{
		{name: "duplicate", assignments: []ModelAssignment{{"responses", "m", "a"}, {"responses", "m", "b"}}},
		{name: "wildcard", assignments: []ModelAssignment{{"responses", "m*", "a"}}},
		{name: "unknown pool", assignments: []ModelAssignment{{"other", "m", "a"}}},
		{name: "missing channel", assignments: []ModelAssignment{{"responses", "m", "missing"}}},
		{name: "channel ACL", assignments: []ModelAssignment{{"responses", "m", "a"}}, channels: []string{"b"}},
		{name: "endpoint ACL", assignments: []ModelAssignment{{"responses", "m", "a"}}, endpoints: []string{"messages"}},
		{name: "model ACL", assignments: []ModelAssignment{{"responses", "m", "a"}}, models: []string{"other"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newOwnershipTestManager(t)
			m.SetAssignmentChannelResolver(func(pool, id string) bool { return id == "a" || id == "b" })
			_, err := m.Create(&CreateAPIKeyRequest{Name: "invalid", ModelAssignments: tc.assignments, AllowedChannelsResp: tc.channels, AllowedEndpoints: tc.endpoints, AllowedModels: tc.models})
			if !errors.Is(err, ErrInvalidModelAssignment) {
				t.Fatalf("got %v, want assignment error", err)
			}
		})
	}
}
