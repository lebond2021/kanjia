package store

import (
	"errors"
	"testing"
)

func TestIsBusy(t *testing.T) {
	cases := []struct {
		err  error
		want bool
	}{
		{nil, false},
		{errors.New("store: insert token: database is locked (517)"), true},
		{errors.New("SQLITE_BUSY: database is locked"), true},
		{errors.New("database table is locked"), true},
		{errors.New("UNIQUE constraint failed: tokens.hash"), false},
		{errors.New("no such table: tokens"), false},
	}
	for _, c := range cases {
		if got := isBusy(c.err); got != c.want {
			t.Errorf("isBusy(%v) = %v, want %v", c.err, got, c.want)
		}
	}
}
