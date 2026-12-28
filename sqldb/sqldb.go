// Package sqldb embeds the sqldb SQL engine in a Go program.
//
//	db, err := sqldb.Open("library.db")
//	if err != nil { ... }
//	defer db.Close()
//	_, err = db.Exec("INSERT INTO loans VALUES (?, ?, ?)", id, book, who)
//	rows, err := db.Query("SELECT title FROM books WHERE id = ?", id)
//
// The package also registers a database/sql driver named "sqldb".
//
// # Durability
//
// Exec outside a transaction, and Tx.Commit, return nil only after the change
// has been synced to disk. If the process dies earlier, the next Open restores
// the state before the statement or transaction.
//
// # Concurrency
//
// A DB and its transactions may be used by multiple goroutines. Operations run
// one at a time: while a transaction is open, Exec, Query and Begin on the DB
// wait until it ends. Calling them from the goroutine that holds the
// transaction therefore deadlocks; use the methods of Tx instead.
//
// A database file must be opened by only one DB at a time, in one process.
// Open returns ErrLocked otherwise. This is not checked on Windows and on file
// systems without locks, where breaking the rule corrupts the file.
package sqldb

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/nyasuto/sql/internal/compiler"
	"github.com/nyasuto/sql/internal/storage"
	"github.com/nyasuto/sql/internal/vm"
)

// Memory is the path that opens a new in-memory database.
const Memory = ":memory:"

var (
	// ErrClosed is returned by operations on a closed DB.
	ErrClosed = errors.New("sqldb: database is closed")
	// ErrTxDone is returned by operations on a finished transaction.
	ErrTxDone = errors.New("sqldb: transaction has already been committed or rolled back")
	// ErrTxFailed is returned by operations on a transaction in which an Exec
	// has failed. Commit and Rollback both discard its changes and end it.
	ErrTxFailed = errors.New("sqldb: an earlier statement in the transaction failed")
	// ErrLocked is returned by Open if the file is open in another DB, in this
	// or another process.
	ErrLocked = storage.ErrLocked
	// ErrNotDatabase is returned by Open for a file that is not a database.
	// The file is left unchanged.
	ErrNotDatabase = storage.ErrNotDatabase
	// ErrDuplicateKey is returned when a row with the same primary key exists.
	ErrDuplicateKey = storage.ErrDuplicateKey
	// ErrFull is returned when the database has reached its maximum size.
	// Deleting rows does not make room.
	ErrFull = storage.ErrFull
)

// DB is an open database.
type DB struct {
	// turn holds one token, owned by the running statement or the open
	// transaction.
	turn   chan struct{}
	closed chan struct{}

	mu    sync.Mutex // guards the fields below, including calls into vm
	pager *storage.Pager
	vm    *vm.VM
	tx    *Tx // open transaction, if any
	done  bool
}

// Result describes what Exec did.
type Result struct {
	// RowsAffected is the number of rows inserted, updated or deleted. An
	// UPDATE counts every row that matches, even if its values stay the same.
	RowsAffected int64
}

// Open opens the database file at path, creating it if it does not exist.
// The path Memory opens a database that lives only until Close.
func Open(path string) (*DB, error) {
	pager := storage.NewMemoryPager()
	if path != Memory {
		var err error
		if pager, err = storage.OpenPager(path); err != nil {
			return nil, fmt.Errorf("sqldb: open %s: %w", path, err)
		}
	}
	engine, err := vm.New(pager)
	if err != nil {
		_ = pager.Close()
		return nil, fmt.Errorf("sqldb: open %s: %w", path, err)
	}
	return &DB{
		turn:   make(chan struct{}, 1),
		closed: make(chan struct{}),
		pager:  pager,
		vm:     engine,
	}, nil
}

// Close closes the database. An open transaction is rolled back.
// Closing a closed DB does nothing.
func (db *DB) Close() error {
	db.mu.Lock()
	defer db.mu.Unlock()
	if db.done {
		return nil
	}
	db.done = true
	db.tx = nil
	close(db.closed)
	if err := db.pager.Close(); err != nil {
		return fmt.Errorf("sqldb: close: %w", err)
	}
	return nil
}

// Exec runs a statement that returns no rows. Each ? in query is replaced by
// the corresponding element of args; see Query for the accepted types.
//
// Outside a transaction the statement is applied completely and synced to
// disk, or not at all.
func (db *DB) Exec(query string, args ...any) (Result, error) {
	return db.exec(context.Background(), query, args)
}

// Query runs a SELECT statement. The result is read completely before Query
// returns, so later changes do not affect it.
//
// The elements of args may be nil (NULL), strings, integers, booleans (stored
// as 1 and 0), types based on these, and implementations of driver.Valuer such
// as sql.NullString.
func (db *DB) Query(query string, args ...any) (*Rows, error) {
	return db.query(context.Background(), query, args)
}

// Begin starts a transaction, waiting for an open one to end. The caller must
// finish it with Commit or Rollback.
func (db *DB) Begin() (*Tx, error) {
	return db.begin(context.Background())
}

func (db *DB) exec(ctx context.Context, query string, args []any) (Result, error) {
	stmt, err := parseExec(query, args)
	if err != nil {
		return Result{}, err
	}
	tx, err := db.begin(ctx)
	if err != nil {
		return Result{}, err
	}
	// Also runs if the engine panics, so that the DB does not stay locked.
	defer func() { _ = tx.Rollback() }()

	result, err := tx.run(stmt)
	if err != nil {
		return Result{}, err
	}
	if err := tx.Commit(); err != nil {
		return Result{}, err
	}
	return result, nil
}

func (db *DB) query(ctx context.Context, query string, args []any) (*Rows, error) {
	stmt, err := parseQuery(query, args)
	if err != nil {
		return nil, err
	}
	if err := db.acquire(ctx); err != nil {
		return nil, err
	}
	defer db.release()

	db.mu.Lock()
	defer db.mu.Unlock()
	if db.done {
		return nil, ErrClosed
	}
	return db.selectRows(stmt)
}

// selectRows runs a SELECT. db.mu must be held.
func (db *DB) selectRows(stmt compiler.Statement) (*Rows, error) {
	result, err := db.vm.Run(stmt)
	if err != nil {
		return nil, fmt.Errorf("sqldb: %w", err)
	}
	return &Rows{columns: result.Columns, values: result.Values}, nil
}

func (db *DB) begin(ctx context.Context) (*Tx, error) {
	if err := db.acquire(ctx); err != nil {
		return nil, err
	}
	db.mu.Lock()
	defer db.mu.Unlock()
	if db.done {
		db.release()
		return nil, ErrClosed
	}
	if _, err := db.vm.Run(&compiler.BeginStatement{}); err != nil {
		db.release()
		return nil, fmt.Errorf("sqldb: %w", err)
	}
	db.tx = &Tx{db: db}
	return db.tx, nil
}

// acquire waits for the turn to use the database.
func (db *DB) acquire(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err // select picks at random if the turn is free as well
	}
	select {
	case db.turn <- struct{}{}:
		return nil
	case <-db.closed:
		return ErrClosed
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (db *DB) release() { <-db.turn }
