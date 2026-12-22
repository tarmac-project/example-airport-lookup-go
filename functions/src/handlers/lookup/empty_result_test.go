package main

import (
	"encoding/json"
	"testing"

	"github.com/tarmac-project/sdk/kv"
	"github.com/tarmac-project/sdk/logging"
	"github.com/tarmac-project/sdk/sql"
)

type lookupLogger struct{ logging.Client }

func (lookupLogger) Error(string) {}

type emptyResultSQL struct {
	sql.Client
	data string
}

func (db emptyResultSQL) Query(string) (sql.QueryResult, error) {
	return sql.QueryResult{Data: []byte(db.data)}, nil
}

type lookupCache struct {
	kv.Client
	value string
	wrote bool
}

func (c lookupCache) Get(string) ([]byte, error) {
	return []byte(c.value), nil
}

func (c *lookupCache) Set(string, []byte) error {
	c.wrote = true
	return nil
}

func TestUnknownAirport(t *testing.T) {
	for _, result := range []string{"null", "[]", ""} {
		for _, cache := range []string{"", `{"local_code":"","name":""}`} {
			store := &lookupCache{value: cache}
			f := Function{kv: store, sql: emptyResultSQL{data: result}, logging: lookupLogger{}}
			body, err := f.Handler([]byte(`{"local_code":"ZZZZ"}`))
			if store.wrote {
				t.Fatalf("cached unknown airport for SQL %q, cache %q", result, cache)
			}
			var response map[string]any
			if err != nil || json.Unmarshal(body, &response) != nil || response["ok"] != false ||
				response["stage"] != "sql_query" || response["error"] != "airport not found" ||
				response["local_code"] != "ZZZZ" {
				t.Fatalf("SQL %q, cache %q: got %s, %v", result, cache, body, err)
			}
		}
	}
}
