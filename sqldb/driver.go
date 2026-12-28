package sqldb

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"sync"
)

func init() {
	sql.Register("sqldb", sqlDriver{})
}

// sqlDriver implements database/sql/driver. The data source name is the path
// given to Open.
type sqlDriver struct{}

func (d sqlDriver) OpenConnector(path string) (driver.Connector, error) {
	return &connector{path: path}, nil
}

func (d sqlDriver) Open(path string) (driver.Conn, error) {
	db, err := Open(path)
	if err != nil {
		return nil, err
	}
	return &conn{db: db, closeDB: true}, nil
}

// connector shares one DB among the connections of a sql.DB, because a file
// must not be opened twice.
type connector struct {
	path string

	mu     sync.Mutex
	db     *DB
	closed bool
}

func (c *connector) Driver() driver.Driver { return sqlDriver{} }

func (c *connector) Connect(context.Context) (driver.Conn, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, ErrClosed
	}
	if c.db == nil {
		db, err := Open(c.path)
		if err != nil {
			return nil, err
		}
		c.db = db
	}
	return &conn{db: c.db}, nil
}

// Close is called by sql.DB.Close.
func (c *connector) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	if c.db == nil {
		return nil
	}
	return c.db.Close()
}

type conn struct {
	db      *DB
	closeDB bool
	tx      *Tx // open transaction, if any
}

var (
	_ driver.ConnBeginTx    = (*conn)(nil)
	_ driver.ExecerContext  = (*conn)(nil)
	_ driver.QueryerContext = (*conn)(nil)
)

func (c *conn) Close() error {
	if c.tx != nil {
		_ = c.tx.Rollback()
		c.tx = nil
	}
	if c.closeDB {
		return c.db.Close()
	}
	return nil
}

func (c *conn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

// BeginTx accepts every isolation level, since transactions run one at a time.
func (c *conn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if opts.ReadOnly {
		return nil, errors.New("sqldb: read-only transactions are not supported")
	}
	tx, err := c.db.begin(ctx)
	if err != nil {
		return nil, err
	}
	c.tx = tx
	return connTx{c}, nil
}

type connTx struct{ conn *conn }

func (t connTx) Commit() error {
	tx := t.conn.tx
	t.conn.tx = nil
	return tx.Commit()
}

func (t connTx) Rollback() error {
	tx := t.conn.tx
	t.conn.tx = nil
	return tx.Rollback()
}

func (c *conn) ExecContext(ctx context.Context, query string, named []driver.NamedValue) (driver.Result, error) {
	args, err := positional(named)
	if err != nil {
		return nil, err
	}
	var result Result
	if c.tx != nil {
		result, err = c.tx.Exec(query, args...)
	} else {
		result, err = c.db.exec(ctx, query, args)
	}
	if err != nil {
		return nil, err
	}
	return driverResult{result.RowsAffected}, nil
}

func (c *conn) QueryContext(ctx context.Context, query string, named []driver.NamedValue) (driver.Rows, error) {
	args, err := positional(named)
	if err != nil {
		return nil, err
	}
	var rows *Rows
	if c.tx != nil {
		rows, err = c.tx.Query(query, args...)
	} else {
		rows, err = c.db.query(ctx, query, args)
	}
	if err != nil {
		return nil, err
	}
	return driverRows{rows}, nil
}

func positional(named []driver.NamedValue) ([]any, error) {
	args := make([]any, len(named))
	for i, arg := range named {
		if arg.Name != "" {
			return nil, fmt.Errorf("sqldb: named argument %q is not supported", arg.Name)
		}
		args[i] = arg.Value
	}
	return args, nil
}

// driverResult has methods where Result has fields.
type driverResult struct{ rowsAffected int64 }

func (r driverResult) RowsAffected() (int64, error) { return r.rowsAffected, nil }

func (r driverResult) LastInsertId() (int64, error) {
	return 0, errors.New("sqldb: LastInsertId is not supported")
}

type driverRows struct{ rows *Rows }

func (r driverRows) Columns() []string { return r.rows.Columns() }
func (r driverRows) Close() error      { return r.rows.Close() }

func (r driverRows) Next(dest []driver.Value) error {
	if !r.rows.Next() {
		return io.EOF
	}
	for i, value := range r.rows.values[r.rows.next-1] {
		dest[i] = value
	}
	return nil
}

func (c *conn) Prepare(query string) (driver.Stmt, error) {
	return &stmt{conn: c, query: query}, nil
}

// stmt keeps the text of a statement, which is parsed on every use.
type stmt struct {
	conn  *conn
	query string
}

var (
	_ driver.StmtExecContext  = (*stmt)(nil)
	_ driver.StmtQueryContext = (*stmt)(nil)
)

func (s *stmt) Close() error  { return nil }
func (s *stmt) NumInput() int { return -1 } // checked when the statement runs

func (s *stmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	return s.conn.ExecContext(ctx, s.query, args)
}

func (s *stmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	return s.conn.QueryContext(ctx, s.query, args)
}

func (s *stmt) Exec(args []driver.Value) (driver.Result, error) {
	return s.ExecContext(context.Background(), toNamed(args))
}

func (s *stmt) Query(args []driver.Value) (driver.Rows, error) {
	return s.QueryContext(context.Background(), toNamed(args))
}

func toNamed(args []driver.Value) []driver.NamedValue {
	named := make([]driver.NamedValue, len(args))
	for i, arg := range args {
		named[i] = driver.NamedValue{Ordinal: i + 1, Value: arg}
	}
	return named
}
