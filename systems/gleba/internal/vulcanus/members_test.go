package vulcanus

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/duckdb/duckdb-go/v2"
)

// newMembersDB creates a DuckDB file at path with a member_info table holding
// the given rows (member_id, primary_name, record JSON).
func newMembersDB(t *testing.T, path string, rows ...[3]string) {
	t.Helper()
	conn, err := duckdb.NewConnector(path, nil)
	if err != nil {
		t.Fatalf("open duckdb: %v", err)
	}
	db := sql.OpenDB(conn)
	defer db.Close()

	if _, err := db.Exec(`CREATE TABLE member_info (record JSON, member_id TEXT, primary_name TEXT, names JSON)`); err != nil {
		t.Fatalf("create table: %v", err)
	}
	for _, r := range rows {
		if _, err := db.Exec(`INSERT INTO member_info (member_id, primary_name, record) VALUES (?, ?, ?)`, r[0], r[1], r[2]); err != nil {
			t.Fatalf("insert member_info: %v", err)
		}
	}
}

func TestMembers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vulcanus.duckdb")
	newMembersDB(t, path,
		[3]string{"140", "Emerald", `{"location":"London, UK","prefixes":["10.1108","10.5848"]}`},
		[3]string{"286", "Oxford University Press", `{"prefixes":["10.1093"]}`},
		// A row with no location and no prefixes.
		[3]string{"1", "Annals of Family Medicine", `{"id":1}`},
		// A malformed id: skipped, not fatal.
		[3]string{"not-a-number", "Bad", `{}`},
	)

	st, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	members, ok, err := st.Members(context.Background())
	if err != nil {
		t.Fatalf("members: %v", err)
	}
	if !ok {
		t.Fatal("member_info reported missing")
	}
	if len(members) != 3 {
		t.Fatalf("members = %d, want 3 (malformed id skipped): %+v", len(members), members)
	}
	if members[0] != (Member{ID: 1, Name: "Annals of Family Medicine", Prefixes: ""}) {
		t.Errorf("first member = %+v, want id 1 with no location or prefixes", members[0])
	}
	if members[1].ID != 140 || members[1].Name != "Emerald" ||
		members[1].Location != "London, UK" || members[1].Prefixes != "10.1108,10.5848" {
		t.Errorf("member 140 = %+v, want Emerald/London, UK/10.1108,10.5848", members[1])
	}
	if members[2].ID != 286 || members[2].Prefixes != "10.1093" {
		t.Errorf("member 286 = %+v, want id 286 with prefix 10.1093", members[2])
	}
}

func TestMembersNoTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vulcanus.duckdb")
	conn, err := duckdb.NewConnector(path, nil)
	if err != nil {
		t.Fatalf("open duckdb: %v", err)
	}
	db := sql.OpenDB(conn)
	if _, err := db.Exec(`CREATE TABLE nauvis (record JSON)`); err != nil {
		t.Fatalf("create table: %v", err)
	}
	db.Close()

	st, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	_, ok, err := st.Members(context.Background())
	if err != nil {
		t.Fatalf("members: %v", err)
	}
	if ok {
		t.Error("member_info reported present, want missing")
	}
}
