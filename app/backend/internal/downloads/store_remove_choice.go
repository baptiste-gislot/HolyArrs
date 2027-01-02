package downloads

import (
	"database/sql"

	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/sources"
)

// settleRemovalTx records what still waits for the Downloader after a person
// removed a download: a removal to ask for, or nothing when they chose Leave
// it there. A wait to clear an imported job takes its files, so it ends too
// when the person keeps them.
func settleRemovalTx(tx *sql.Tx, id int64, c RemoveChoice, gone, later bool) error {
	if !c.DeleteFiles {
		if _, err := tx.Exec("UPDATE downloads SET clear_retry_at = NULL, clear_tries = 0, clear_error = '' WHERE id = ?", id); err != nil {
			return err
		}
	}
	// With the Downloader gone there is nothing to ask it.
	if gone && !c.stays() {
		return nil
	}
	var pending any // nil: nothing to ask
	switch {
	case c.stays():
	case later:
		pending = removalCheckLater
	case c.DeleteFiles:
		pending = 1
	default:
		pending = 0
	}
	_, err := tx.Exec("UPDATE downloads SET removal_pending = ?, removal_retry_at = NULL, removal_tries = 0, removal_refused = '' WHERE id = ?", pending, id)
	return err
}

// pickAgainTx, when want, lets the Release of a removed Download be picked
// again, unless another Download of it goes on or was finished.
func pickAgainTx(tx *sql.Tx, releaseID *int64, want bool, by domain.Actor) error {
	if !want || releaseID == nil {
		return nil
	}
	var used bool
	if err := tx.QueryRow("SELECT EXISTS (SELECT 1 FROM downloads WHERE release_id = ? AND state NOT IN ("+gonePendingStates+"))", *releaseID).Scan(&used); err != nil || used {
		return err
	}
	return sources.PassOverRemovedTx(tx, *releaseID, by)
}
