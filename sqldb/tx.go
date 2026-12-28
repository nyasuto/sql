package sqldb

import (
	"fmt"

	"github.com/nyasuto/sql/internal/compiler"
)

// Tx is an open transaction.
//
// If Exec fails, the statement may have been applied in part, so the
// transaction can only be rolled back: Exec, Query and Commit return
// ErrTxFailed from then on.
type Tx struct {
	db     *DB
	failed bool // guarded by db.mu
}

// Exec runs a statement in the transaction. See DB.Exec.
func (tx *Tx) Exec(query string, args ...any) error {
	_, err := tx.exec(query, args)
	return err
}

func (tx *Tx) exec(query string, args []any) (int, error) {
	stmt, err := parseExec(query, args)
	if err != nil {
		tx.db.mu.Lock()
		defer tx.db.mu.Unlock()
		tx.failed = true
		return 0, err
	}
	return tx.run(stmt)
}

func (tx *Tx) run(stmt compiler.Statement) (int, error) {
	tx.db.mu.Lock()
	defer tx.db.mu.Unlock()
	if err := tx.check(); err != nil {
		return 0, err
	}
	tx.failed = true // stays set if the engine returns an error or panics
	result, err := tx.db.vm.Run(stmt)
	if err != nil {
		return 0, fmt.Errorf("sqldb: %w", err)
	}
	tx.failed = false
	return result.RowsAffected, nil
}

// Query runs a SELECT statement in the transaction and sees its changes.
// See DB.Query.
func (tx *Tx) Query(query string, args ...any) (*Rows, error) {
	stmt, err := parseQuery(query, args)
	if err != nil {
		return nil, err
	}
	tx.db.mu.Lock()
	defer tx.db.mu.Unlock()
	if err := tx.check(); err != nil {
		return nil, err
	}
	return tx.db.selectRows(stmt)
}

// Commit makes the changes permanent. It returns nil only after they have been
// synced to disk. If it returns an error other than ErrTxFailed, the
// transaction is over and its changes are discarded.
func (tx *Tx) Commit() error {
	tx.db.mu.Lock()
	defer tx.db.mu.Unlock()
	if err := tx.check(); err != nil {
		return err
	}
	if _, err := tx.db.vm.Run(&compiler.CommitStatement{}); err != nil {
		_ = tx.rollback()
		return fmt.Errorf("sqldb: %w", err)
	}
	tx.end()
	return nil
}

// Rollback discards the changes. After Commit or Rollback it returns
// ErrTxDone, so it is safe to defer.
func (tx *Tx) Rollback() error {
	tx.db.mu.Lock()
	defer tx.db.mu.Unlock()
	if err := tx.check(); err != nil && err != ErrTxFailed {
		return err
	}
	return tx.rollback()
}

func (tx *Tx) rollback() error {
	defer tx.end()
	if _, err := tx.db.vm.Run(&compiler.RollbackStatement{}); err != nil {
		return fmt.Errorf("sqldb: %w", err)
	}
	return nil
}

// check reports why the transaction cannot be used. db.mu must be held.
func (tx *Tx) check() error {
	switch {
	case tx.db.done:
		return ErrClosed
	case tx.db.tx != tx:
		return ErrTxDone
	case tx.failed:
		return ErrTxFailed
	default:
		return nil
	}
}

// end gives the turn to the next waiting operation. db.mu must be held.
func (tx *Tx) end() {
	tx.db.tx = nil
	tx.db.release()
}
