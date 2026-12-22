package sqlwrite

import (
	"errors"
	"testing"

	"github.com/tarmac-project/sdk"
	"github.com/tarmac-project/sdk/sql"
)

type testClient struct {
	sql.Client
	err            error
	execs, queries int
}

func (c *testClient) Exec(string) (sql.ExecResult, error) {
	c.execs++
	return sql.ExecResult{}, c.err
}

func (c *testClient) Query(string) (sql.QueryResult, error) {
	c.queries++
	return sql.QueryResult{}, nil
}

func TestCallbackSelection(t *testing.T) {
	missing := errors.Join(sdk.ErrHostCall, errors.New("Host error: callback not found"))
	timeout := errors.Join(sdk.ErrHostCall, errors.New("timeout"))
	for _, tc := range []struct {
		name           string
		err            error
		execs, queries int
		wantErr        error
	}{
		{"native", nil, 2, 0, nil},
		{"release", missing, 1, 2, nil},
		{"ambiguous failure", timeout, 2, 0, timeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &testClient{err: tc.err}
			write := New(client)
			for range 2 {
				if err := write("statement"); !errors.Is(err, tc.wantErr) {
					t.Fatalf("unexpected result %v", err)
				}
			}
			if client.execs != tc.execs || client.queries != tc.queries {
				t.Fatalf("execs %d, queries %d", client.execs, client.queries)
			}
		})
	}
}
