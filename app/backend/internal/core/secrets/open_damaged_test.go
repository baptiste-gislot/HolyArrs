package secrets

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
)

// A check value that cannot be read is not a wrong key: a new version that
// damaged it must still count as a failed start.
func TestOpenDamagedCheckValueIsNotAWrongKey(t *testing.T) {
	dir := t.TempDir()
	s, err := database.Open(dir, database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	key, err := LoadKey(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(context.Background(), s, key); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"", "v1:not base64", "v1:"} {
		if err := s.Write(context.Background(), func(tx *sql.Tx) error {
			_, err := tx.Exec("UPDATE secrets SET value = ? WHERE kind = ?", value, checkKind)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(context.Background(), s, key); err == nil || errors.Is(err, ErrWrongKey) {
			t.Fatalf("%q: %v", value, err)
		}
	}
}
