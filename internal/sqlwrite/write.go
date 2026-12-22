// Package sqlwrite runs airport statements on both supported Tarmac hosts.
package sqlwrite

import (
	"errors"

	"github.com/tarmac-project/sdk"
	"github.com/tarmac-project/sdk/sql"
)

// New returns a statement writer for a single sequential batch.
// Tarmac v0.10.0 only registered sql.query. Switch once on that exact
// missing callback, never after an ambiguous transport or database error.
func New(db sql.Client) func(string) error {
	queryOnly := false
	return func(statement string) error {
		if !queryOnly {
			_, err := db.Exec(statement)
			if !errors.Is(err, sdk.ErrHostCall) || err.Error() != sdk.ErrHostCall.Error()+"\nHost error: callback not found" {
				return err
			}
			queryOnly = true
		}
		_, err := db.Query(statement)
		return err
	}
}
