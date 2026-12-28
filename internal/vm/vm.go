package vm

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/nyasuto/sql/internal/compiler"
	"github.com/nyasuto/sql/internal/storage"
)

// Result represents the output of a SQL statement execution.
type Result struct {
	Columns      []string
	Rows         [][]string // values formatted as text, NULL as ""
	Values       [][]any    // the same rows as nil (NULL), int64, float64 or string
	Message      string
	RowsAffected int // rows changed by INSERT, UPDATE or DELETE
}

// VM executes SQL statements against the storage engine.
type VM struct {
	pager  *storage.Pager
	tables map[string]*storage.Table

	// Transaction state
	inTransaction bool
	txTableState  map[string]*txTableSnap // nil = table did not exist before tx
}

// txTableSnap holds a snapshot of a table's metadata for rollback.
type txTableSnap struct {
	table     *storage.Table
	rootPage  uint32
	nextRowID uint32
}

// New creates a new VM with the given pager.
// If the pager already has pages, the catalog is loaded from page 0.
func New(pager *storage.Pager) (*VM, error) {
	vm := &VM{
		pager:  pager,
		tables: make(map[string]*storage.Table),
	}

	if pager.NumPages() > 0 {
		if err := vm.loadCatalog(); err != nil {
			return nil, fmt.Errorf("load catalog: %w", err)
		}
	}

	return vm, nil
}

// loadCatalog reads the table catalog from page 0 and reconstructs tables.
func (vm *VM) loadCatalog() error {
	page, err := vm.pager.GetPage(storage.CatalogPage)
	if err != nil {
		return err
	}

	entries, err := storage.DeserializeCatalog(page)
	if err != nil {
		return err
	}

	for _, e := range entries {
		name := strings.ToLower(e.Schema.TableName)
		table := &storage.Table{
			Schema:    e.Schema,
			Pager:     vm.pager,
			RootPage:  e.RootPage,
			NextRowID: e.NextRowID,
		}
		if e.Schema.PrimaryKey < 0 {
			if err := table.RestoreNextRowID(); err != nil {
				return fmt.Errorf("table %q: %w", e.Schema.TableName, err)
			}
		}
		vm.tables[name] = table
	}

	return nil
}

// saveCatalog writes the current table catalog to page 0.
func (vm *VM) saveCatalog() error {
	page, err := vm.pager.GetPage(storage.CatalogPage)
	if err != nil {
		return err
	}

	entries := make([]*storage.CatalogEntry, 0, len(vm.tables))
	for _, table := range vm.tables {
		entries = append(entries, &storage.CatalogEntry{
			Schema:    table.Schema,
			RootPage:  table.RootPage,
			NextRowID: table.NextRowID,
		})
	}

	return storage.SerializeCatalog(page, entries, vm.pager.NumPages())
}

// Execute runs a SQL statement and returns the result, with Rows filled in.
func (vm *VM) Execute(stmt compiler.Statement) (*Result, error) {
	result, err := vm.Run(stmt)
	if err != nil {
		return nil, err
	}
	for _, values := range result.Values {
		row := make([]string, len(values))
		for i, v := range values {
			row[i] = formatResult(v)
		}
		result.Rows = append(result.Rows, row)
	}
	return result, nil
}

// Run is like Execute but leaves Rows empty, for callers that only need Values.
func (vm *VM) Run(stmt compiler.Statement) (*Result, error) {
	switch s := stmt.(type) {
	case *compiler.CreateTableStatement:
		return vm.execCreateTable(s)
	case *compiler.InsertStatement:
		return vm.execInsert(s)
	case *compiler.SelectStatement:
		return vm.execSelect(s)
	case *compiler.DropTableStatement:
		return vm.execDropTable(s)
	case *compiler.DeleteStatement:
		return vm.execDelete(s)
	case *compiler.UpdateStatement:
		return vm.execUpdate(s)
	case *compiler.BeginStatement:
		return vm.execBegin()
	case *compiler.CommitStatement:
		return vm.execCommit()
	case *compiler.RollbackStatement:
		return vm.execRollback()
	default:
		return nil, fmt.Errorf("unsupported statement type: %T", stmt)
	}
}

func (vm *VM) execCreateTable(stmt *compiler.CreateTableStatement) (*Result, error) {
	name := strings.ToLower(stmt.TableName)
	if _, exists := vm.tables[name]; exists {
		return nil, fmt.Errorf("table %q already exists", stmt.TableName)
	}

	schema := &storage.Schema{
		TableName:  stmt.TableName,
		Columns:    make([]storage.ColumnSchema, len(stmt.Columns)),
		PrimaryKey: -1,
	}

	for i, col := range stmt.Columns {
		schema.Columns[i] = storage.ColumnSchema{
			Name: col.Name,
			Type: col.Type,
		}
		if col.PrimaryKey {
			schema.PrimaryKey = i
		}
	}

	if vm.pager.NumPages() == 0 {
		// The first page of a new database is the catalog.
		if _, _, err := vm.pager.AllocatePage(); err != nil {
			return nil, fmt.Errorf("create catalog: %w", err)
		}
	}
	table, err := storage.InitTable(schema, vm.pager)
	if err != nil {
		return nil, fmt.Errorf("init table: %w", err)
	}

	vm.tables[name] = table
	if err := vm.saveCatalog(); err != nil {
		delete(vm.tables, name)
		return nil, fmt.Errorf("save catalog: %w", err)
	}

	return &Result{Message: fmt.Sprintf("Table %q created.", stmt.TableName)}, nil
}

func (vm *VM) execDropTable(stmt *compiler.DropTableStatement) (*Result, error) {
	name := strings.ToLower(stmt.TableName)
	if _, exists := vm.tables[name]; !exists {
		return nil, fmt.Errorf("table %q does not exist", stmt.TableName)
	}

	delete(vm.tables, name)

	if err := vm.saveCatalog(); err != nil {
		return nil, fmt.Errorf("save catalog: %w", err)
	}

	return &Result{Message: fmt.Sprintf("Table %q dropped.", stmt.TableName)}, nil
}

func (vm *VM) execInsert(stmt *compiler.InsertStatement) (*Result, error) {
	name := strings.ToLower(stmt.TableName)
	table, exists := vm.tables[name]
	if !exists {
		return nil, fmt.Errorf("table %q does not exist", stmt.TableName)
	}

	schema := table.Schema

	// Build the row from values
	row := &storage.Row{Values: make([]storage.Value, len(schema.Columns))}

	if len(stmt.Columns) > 0 {
		// Column list specified: map values to columns, unspecified columns get NULL
		if len(stmt.Columns) != len(stmt.Values) {
			return nil, fmt.Errorf("column count (%d) does not match value count (%d)", len(stmt.Columns), len(stmt.Values))
		}
		// Initialize all columns to NULL
		for i := range schema.Columns {
			row.Values[i] = storage.Value{Type: schema.Columns[i].Type, IsNull: true}
		}
		for i, colName := range stmt.Columns {
			colIdx := findColumn(schema, colName)
			if colIdx < 0 {
				return nil, fmt.Errorf("unknown column %q in table %q", colName, stmt.TableName)
			}
			val, err := evalLiteral(stmt.Values[i], schema.Columns[colIdx])
			if err != nil {
				return nil, err
			}
			row.Values[colIdx] = val
		}
	} else {
		// No column list: values map positionally
		if len(stmt.Values) != len(schema.Columns) {
			return nil, fmt.Errorf("value count (%d) does not match column count (%d)", len(stmt.Values), len(schema.Columns))
		}
		for i, expr := range stmt.Values {
			val, err := evalLiteral(expr, schema.Columns[i])
			if err != nil {
				return nil, err
			}
			row.Values[i] = val
		}
	}

	if schema.PrimaryKey >= 0 {
		if err := checkPrimaryKey(schema, row.Values[schema.PrimaryKey]); err != nil {
			return nil, err
		}
	}
	if err := table.InsertRow(row); err != nil {
		return nil, fmt.Errorf("insert: %w", err)
	}

	return &Result{Message: "1 row inserted.", RowsAffected: 1}, nil
}

func (vm *VM) execSelect(stmt *compiler.SelectStatement) (*Result, error) {
	name := strings.ToLower(stmt.TableName)
	table, exists := vm.tables[name]
	if !exists {
		return nil, fmt.Errorf("table %q does not exist", stmt.TableName)
	}

	schema := table.Schema

	// Check if this is an aggregate query
	if hasAggregate(stmt.Columns) {
		return vm.execSelectAggregate(table, stmt)
	}

	// Determine output columns
	outputCols, colIndices, err := resolveSelectColumns(schema, stmt.Columns)
	if err != nil {
		return nil, err
	}

	matchedRows, err := matchRows(table, stmt.Where)
	if err != nil {
		return nil, err
	}

	// Sort if ORDER BY is specified
	if len(stmt.OrderBy) > 0 {
		if err := sortRows(schema, matchedRows, stmt.OrderBy); err != nil {
			return nil, err
		}
	}

	// Apply LIMIT / OFFSET
	matchedRows = applyLimitOffset(matchedRows, stmt.Limit, stmt.Offset)

	return &Result{Columns: outputCols, Values: projectRows(matchedRows, colIndices)}, nil
}

// projectRows picks the given columns from each row.
func projectRows(rows []*storage.Row, colIndices []int) [][]any {
	if len(rows) == 0 {
		return nil
	}
	values := make([][]any, len(rows))
	for i, row := range rows {
		out := make([]any, len(colIndices))
		for j, idx := range colIndices {
			out[j] = resultValue(row.Values[idx])
		}
		values[i] = out
	}
	return values
}

// resultValue converts a stored value to its form in Result.Values.
func resultValue(v storage.Value) any {
	switch {
	case v.IsNull:
		return nil
	case v.Type == storage.ColumnTypeInt:
		return int64(v.IntVal)
	default:
		return v.StrVal
	}
}

// formatResult formats an element of Result.Values as text.
func formatResult(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	case int64:
		return strconv.FormatInt(v, 10)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return fmt.Sprint(v)
	}
}

// applyLimitOffset applies OFFSET then LIMIT to a row slice.
func applyLimitOffset(rows []*storage.Row, limit, offset *int) []*storage.Row {
	if offset != nil {
		if *offset >= len(rows) {
			return nil
		}
		rows = rows[*offset:]
	}
	if limit != nil && *limit < len(rows) {
		rows = rows[:*limit]
	}
	return rows
}

// hasAggregate checks if any of the select columns contain aggregate functions.
func hasAggregate(columns []compiler.Expression) bool {
	for _, col := range columns {
		if _, ok := col.(*compiler.FunctionCallExpr); ok {
			return true
		}
	}
	return false
}

// execSelectAggregate handles SELECT with aggregate functions (COUNT, MIN, MAX).
func (vm *VM) execSelectAggregate(table *storage.Table, stmt *compiler.SelectStatement) (*Result, error) {
	matchedRows, err := matchRows(table, stmt.Where)
	if err != nil {
		return nil, err
	}

	result := &Result{}
	var values []any
	for _, col := range stmt.Columns {
		fn, ok := col.(*compiler.FunctionCallExpr)
		if !ok {
			return nil, fmt.Errorf("mixed aggregate and non-aggregate columns are not supported")
		}
		agg, err := resolveAggregate(table.Schema, fn)
		if err != nil {
			return nil, err
		}
		result.Columns = append(result.Columns, agg.name)
		values = append(values, agg.compute(matchedRows))
	}
	result.Values = [][]any{values}
	return result, nil
}

// aggregate is an aggregate function whose argument has been checked.
type aggregate struct {
	name    string // of the result column
	compute func(rows []*storage.Row) any
}

// resolveAggregate checks fn without looking at any rows, so that a mistake is
// an error for an empty table too.
func resolveAggregate(schema *storage.Schema, fn *compiler.FunctionCallExpr) (aggregate, error) {
	funcName := strings.ToUpper(fn.Name)

	var ofValues func(values []storage.Value) any
	switch funcName {
	case "COUNT":
		compute, err := resolveCount(schema, fn.Args)
		return aggregate{fmt.Sprintf("COUNT(%s)", formatFuncArgs(fn.Args)), compute}, err
	case "MIN":
		ofValues = minValue
	case "MAX":
		ofValues = maxValue
	case "SUM":
		ofValues = func(values []storage.Value) any { return sumValues(values) }
	case "AVG":
		ofValues = func(values []storage.Value) any { return float64(sumValues(values)) / float64(len(values)) }
	default:
		return aggregate{}, fmt.Errorf("unknown aggregate function: %s", funcName)
	}

	if len(fn.Args) != 1 {
		return aggregate{}, fmt.Errorf("%s requires exactly 1 argument", funcName)
	}
	colIdx, err := resolveAggColumn(schema, fn.Args[0])
	if err != nil {
		return aggregate{}, err
	}
	return aggregate{
		name: fmt.Sprintf("%s(%s)", funcName, schema.Columns[colIdx].Name),
		compute: func(rows []*storage.Row) any {
			values := nonNullValues(rows, colIdx)
			if len(values) == 0 {
				return nil
			}
			return ofValues(values)
		},
	}, nil
}

// resolveCount handles COUNT, which also takes *, literals and nothing at all.
// Support for other expressions in resolveOperand has to be added here as well.
func resolveCount(schema *storage.Schema, args []compiler.Expression) (func(rows []*storage.Row) any, error) {
	countAll := func(rows []*storage.Row) any { return int64(len(rows)) }
	if len(args) == 0 {
		return countAll, nil
	}
	if len(args) > 1 {
		return nil, fmt.Errorf("COUNT takes at most 1 argument")
	}
	switch args[0].(type) {
	case *compiler.StarExpr, *compiler.IntegerLiteral, *compiler.StringLiteral:
		return countAll, nil
	case *compiler.NullLiteral:
		return func([]*storage.Row) any { return int64(0) }, nil
	}
	colIdx, err := resolveAggColumn(schema, args[0])
	if err != nil {
		return nil, err
	}
	return func(rows []*storage.Row) any { return int64(len(nonNullValues(rows, colIdx))) }, nil
}

func nonNullValues(rows []*storage.Row, colIdx int) []storage.Value {
	values := make([]storage.Value, 0, len(rows))
	for _, row := range rows {
		if value := row.Values[colIdx]; !value.IsNull {
			values = append(values, value)
		}
	}
	return values
}

func formatFuncArgs(args []compiler.Expression) string {
	if len(args) == 1 {
		if _, ok := args[0].(*compiler.StarExpr); ok {
			return "*"
		}
		if ident, ok := args[0].(*compiler.IdentExpr); ok {
			return ident.Name
		}
	}
	return "..."
}

func resolveAggColumn(schema *storage.Schema, expr compiler.Expression) (int, error) {
	ident, ok := expr.(*compiler.IdentExpr)
	if !ok {
		return -1, fmt.Errorf("aggregate function argument must be a column name")
	}
	idx := findColumn(schema, ident.Name)
	if idx < 0 {
		return -1, fmt.Errorf("unknown column %q", ident.Name)
	}
	return idx, nil
}

func minValue(values []storage.Value) any {
	return resultValue(slices.MinFunc(values, compareValues))
}

func maxValue(values []storage.Value) any {
	return resultValue(slices.MaxFunc(values, compareValues))
}

// sumValues adds up INTEGER values. TEXT counts as 0, unlike in SQLite, which
// reads it as a number (see backlog.md).
func sumValues(values []storage.Value) int64 {
	var sum int64
	for _, value := range values {
		sum += int64(value.IntVal)
	}
	return sum
}

func sortRows(schema *storage.Schema, rows []*storage.Row, orderBy []compiler.OrderByClause) error {
	// Resolve column indices
	type orderCol struct {
		idx  int
		desc bool
	}
	cols := make([]orderCol, len(orderBy))
	for i, ob := range orderBy {
		idx := findColumn(schema, ob.Column)
		if idx < 0 {
			return fmt.Errorf("unknown column %q in ORDER BY", ob.Column)
		}
		cols[i] = orderCol{idx: idx, desc: ob.Desc}
	}

	sort.SliceStable(rows, func(i, j int) bool {
		for _, c := range cols {
			order := compareValues(rows[i].Values[c.idx], rows[j].Values[c.idx])
			if order == 0 {
				continue
			}
			if c.desc {
				return order > 0
			}
			return order < 0
		}
		return false
	})
	return nil
}

// matchRows returns the rows for which where is true, or all rows if it is nil,
// in key order. Every statement with a WHERE clause selects its rows here, so
// this is the place to add access paths such as indexes. An access path only
// narrows down the rows to read; where is still evaluated on each of them.
func matchRows(table *storage.Table, where compiler.Expression) ([]*storage.Row, error) {
	// Otherwise a misspelt name goes unnoticed as long as no row is read.
	if err := checkColumns(table.Schema, where); err != nil {
		return nil, err
	}

	var candidates []*storage.Row
	var err error
	minKey, maxKey, ok := primaryKeyRange(table.Schema, where)
	switch {
	case ok && minKey == maxKey:
		var row *storage.Row
		row, err = table.FindRowByKey(minKey)
		if err == nil {
			candidates = []*storage.Row{row}
		} else if errors.Is(err, storage.ErrKeyNotFound) {
			err = nil
		}
	case ok:
		candidates, err = table.ScanRowsInRange(minKey, maxKey)
	default:
		candidates, err = table.ScanRows()
	}
	if err != nil {
		return nil, fmt.Errorf("scan: %w", err)
	}
	if where == nil {
		return candidates, nil
	}

	var matched []*storage.Row
	for _, row := range candidates {
		ok, err := evalWhere(table.Schema, row, where)
		if err != nil {
			return nil, err
		}
		if ok {
			matched = append(matched, row)
		}
	}
	return matched, nil
}

// checkColumns returns an error if expr names a column that does not exist.
func checkColumns(schema *storage.Schema, expr compiler.Expression) error {
	switch e := expr.(type) {
	case *compiler.IdentExpr:
		if findColumn(schema, e.Name) < 0 {
			return fmt.Errorf("unknown column %q", e.Name)
		}
	case *compiler.BinaryExpr:
		return errors.Join(checkColumns(schema, e.Left), checkColumns(schema, e.Right))
	case *compiler.LikeExpr:
		return errors.Join(checkColumns(schema, e.Expr), checkColumns(schema, e.Pattern))
	case *compiler.IsNullExpr:
		return checkColumns(schema, e.Expr)
	case *compiler.IsNotNullExpr:
		return checkColumns(schema, e.Expr)
	}
	return nil
}

// primaryKeyRange returns keys between which every row matching where must be,
// for conditions such as "id = 5" and "id >= 10 AND id <= 20". Negative keys are
// left to a full scan, since keys are stored unsigned and sort them last.
func primaryKeyRange(schema *storage.Schema, where compiler.Expression) (minKey, maxKey uint32, ok bool) {
	if schema.PrimaryKey < 0 || schema.Columns[schema.PrimaryKey].Type != storage.ColumnTypeInt || where == nil {
		return 0, 0, false
	}
	pkColName := schema.Columns[schema.PrimaryKey].Name

	hasMin, hasMax := false, false
	atLeast := func(key uint32) {
		if !hasMin || key > minKey {
			minKey, hasMin = key, true
		}
	}
	atMost := func(key uint32) {
		if !hasMax || key < maxKey {
			maxKey, hasMax = key, true
		}
	}
	for _, cond := range flattenAnd(where) {
		bin, isBinary := cond.(*compiler.BinaryExpr)
		if !isBinary {
			continue
		}
		op := bin.Op
		key, isBound := primaryKeyBound(pkColName, bin.Left, bin.Right)
		if !isBound {
			key, isBound = primaryKeyBound(pkColName, bin.Right, bin.Left)
			op = flipOp(op)
		}
		if !isBound {
			continue
		}
		// Including the key itself for < and > reads one row too many at most.
		switch op {
		case compiler.TokenEquals:
			atLeast(key)
			atMost(key)
		case compiler.TokenGT, compiler.TokenGTEq:
			atLeast(key)
		case compiler.TokenLT, compiler.TokenLTEq:
			atMost(key)
		}
	}
	return minKey, maxKey, hasMin && hasMax
}

// flattenAnd extracts all conditions from a top-level AND chain.
func flattenAnd(expr compiler.Expression) []compiler.Expression {
	bin, ok := expr.(*compiler.BinaryExpr)
	if !ok || bin.Op != compiler.TokenAnd {
		return []compiler.Expression{expr}
	}
	return append(flattenAnd(bin.Left), flattenAnd(bin.Right)...)
}

// primaryKeyBound returns the key if column is the primary key and value is a
// literal that is one.
func primaryKeyBound(pkColName string, column, value compiler.Expression) (uint32, bool) {
	ident, ok := column.(*compiler.IdentExpr)
	if !ok || !strings.EqualFold(ident.Name, pkColName) {
		return 0, false
	}
	var text string
	switch lit := value.(type) {
	case *compiler.IntegerLiteral:
		text = lit.Value
	case *compiler.StringLiteral:
		text = lit.Value
	default:
		return 0, false
	}
	n, err := strconv.ParseInt(text, 10, 32)
	if err != nil || n < 0 {
		return 0, false
	}
	return uint32(n), true
}

func flipOp(op compiler.TokenType) compiler.TokenType {
	switch op {
	case compiler.TokenGT:
		return compiler.TokenLT
	case compiler.TokenGTEq:
		return compiler.TokenLTEq
	case compiler.TokenLT:
		return compiler.TokenGT
	case compiler.TokenLTEq:
		return compiler.TokenGTEq
	default:
		return op
	}
}

func resolveSelectColumns(schema *storage.Schema, exprs []compiler.Expression) ([]string, []int, error) {
	var names []string
	var indices []int

	for _, expr := range exprs {
		switch e := expr.(type) {
		case *compiler.StarExpr:
			for i, col := range schema.Columns {
				names = append(names, col.Name)
				indices = append(indices, i)
			}
		case *compiler.IdentExpr:
			idx := findColumn(schema, e.Name)
			if idx < 0 {
				return nil, nil, fmt.Errorf("unknown column %q", e.Name)
			}
			names = append(names, schema.Columns[idx].Name)
			indices = append(indices, idx)
		default:
			return nil, nil, fmt.Errorf("unsupported expression in SELECT columns: %T", expr)
		}
	}
	return names, indices, nil
}

func findColumn(schema *storage.Schema, name string) int {
	lower := strings.ToLower(name)
	for i, col := range schema.Columns {
		if strings.ToLower(col.Name) == lower {
			return i
		}
	}
	return -1
}

// evalLiteral evaluates a literal to be stored in a column. A value of the
// other type is converted if that loses nothing, as in SQLite. Errors name the
// column but not the value, which may be a secret passed in the wrong place.
func evalLiteral(expr compiler.Expression, col storage.ColumnSchema) (storage.Value, error) {
	var text string
	switch e := expr.(type) {
	case *compiler.IntegerLiteral:
		text = integerText(e)
	case *compiler.StringLiteral:
		text = e.Value
	case *compiler.NullLiteral:
		return storage.Value{Type: col.Type, IsNull: true}, nil
	default:
		return storage.Value{}, fmt.Errorf("unsupported value expression: %T", expr)
	}

	if col.Type == storage.ColumnTypeText {
		return storage.Value{Type: col.Type, StrVal: text}, nil
	}
	n, err := strconv.ParseInt(text, 10, 32)
	if errors.Is(err, strconv.ErrRange) {
		return storage.Value{}, fmt.Errorf("value for column %q is out of range (32-bit INTEGER)", col.Name)
	}
	if err != nil {
		return storage.Value{}, fmt.Errorf("value for INTEGER column %q is not an integer", col.Name)
	}
	return storage.Value{Type: col.Type, IntVal: int32(n)}, nil
}

// checkPrimaryKey rejects NULL, which would be stored under the same key as 0.
// Rows that an earlier version stored that way can still be read, updated and
// deleted.
func checkPrimaryKey(schema *storage.Schema, value storage.Value) error {
	if value.IsNull {
		return fmt.Errorf("primary key %q cannot be NULL", schema.Columns[schema.PrimaryKey].Name)
	}
	return nil
}

func evalWhere(schema *storage.Schema, row *storage.Row, expr compiler.Expression) (bool, error) {
	switch e := expr.(type) {
	case *compiler.BinaryExpr:
		switch e.Op {
		case compiler.TokenAnd:
			left, err := evalWhere(schema, row, e.Left)
			if err != nil {
				return false, err
			}
			if !left {
				return false, nil
			}
			return evalWhere(schema, row, e.Right)
		case compiler.TokenOr:
			left, err := evalWhere(schema, row, e.Left)
			if err != nil {
				return false, err
			}
			if left {
				return true, nil
			}
			return evalWhere(schema, row, e.Right)
		case compiler.TokenEquals, compiler.TokenNotEq, compiler.TokenLT, compiler.TokenGT, compiler.TokenLTEq, compiler.TokenGTEq:
			return evalComparison(schema, row, e)
		default:
			return false, fmt.Errorf("unsupported binary operator in WHERE")
		}
	case *compiler.LikeExpr:
		text, err := resolveOperand(schema, row, e.Expr)
		if err != nil {
			return false, err
		}
		pattern, err := resolveOperand(schema, row, e.Pattern)
		if err != nil {
			return false, err
		}
		if text.isNull || pattern.isNull {
			return false, nil
		}
		matched := matchLike(text.text(), pattern.text())
		if e.Not {
			return !matched, nil
		}
		return matched, nil
	case *compiler.IsNullExpr:
		val, err := resolveOperand(schema, row, e.Expr)
		if err != nil {
			return false, err
		}
		return val.isNull, nil
	case *compiler.IsNotNullExpr:
		val, err := resolveOperand(schema, row, e.Expr)
		if err != nil {
			return false, err
		}
		return !val.isNull, nil
	default:
		return false, fmt.Errorf("unsupported WHERE expression: %T", expr)
	}
}

func evalComparison(schema *storage.Schema, row *storage.Row, expr *compiler.BinaryExpr) (bool, error) {
	left, err := resolveOperand(schema, row, expr.Left)
	if err != nil {
		return false, err
	}
	right, err := resolveOperand(schema, row, expr.Right)
	if err != nil {
		return false, err
	}

	// SQL standard: any comparison with NULL yields false
	if left.isNull || right.isNull {
		return false, nil
	}

	order := compareOperands(left, right)

	switch expr.Op {
	case compiler.TokenEquals:
		return order == 0, nil
	case compiler.TokenNotEq:
		return order != 0, nil
	case compiler.TokenLT:
		return order < 0, nil
	case compiler.TokenGT:
		return order > 0, nil
	case compiler.TokenLTEq:
		return order <= 0, nil
	case compiler.TokenGTEq:
		return order >= 0, nil
	default:
		return false, fmt.Errorf("unsupported comparison operator")
	}
}

// compareValues orders two values of one column for ORDER BY, MIN and MAX. NULL
// is lower than any other value. WHERE compares with compareOperands instead.
func compareValues(a, b storage.Value) int {
	switch {
	case a.IsNull && b.IsNull:
		return 0
	case a.IsNull:
		return -1
	case b.IsNull:
		return 1
	case a.Type == storage.ColumnTypeInt:
		return cmp.Compare(a.IntVal, b.IntVal)
	default:
		return cmp.Compare(a.StrVal, b.StrVal)
	}
}

func (vm *VM) execDelete(stmt *compiler.DeleteStatement) (*Result, error) {
	name := strings.ToLower(stmt.TableName)
	table, exists := vm.tables[name]
	if !exists {
		return nil, fmt.Errorf("table %q does not exist", stmt.TableName)
	}

	rows, err := matchRows(table, stmt.Where)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if err := table.DeleteRowByKey(row.Key); err != nil {
			return nil, fmt.Errorf("delete: %w", err)
		}
	}
	deleted := len(rows)

	return &Result{Message: fmt.Sprintf("%d row(s) deleted.", deleted), RowsAffected: deleted}, nil
}

func (vm *VM) execUpdate(stmt *compiler.UpdateStatement) (*Result, error) {
	name := strings.ToLower(stmt.TableName)
	table, exists := vm.tables[name]
	if !exists {
		return nil, fmt.Errorf("table %q does not exist", stmt.TableName)
	}

	schema := table.Schema

	// Resolve SET clause column indices and values
	type setEntry struct {
		colIdx int
		value  storage.Value
	}
	var sets []setEntry
	for _, sc := range stmt.SetClauses {
		idx := findColumn(schema, sc.Column)
		if idx < 0 {
			return nil, fmt.Errorf("unknown column %q in SET clause", sc.Column)
		}
		value, err := evalLiteral(sc.Value, schema.Columns[idx])
		if err != nil {
			return nil, err
		}
		if idx == schema.PrimaryKey {
			if err := checkPrimaryKey(schema, value); err != nil {
				return nil, err
			}
		}
		sets = append(sets, setEntry{colIdx: idx, value: value})
	}

	rows, err := matchRows(table, stmt.Where)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		for _, s := range sets {
			row.Values[s.colIdx] = s.value
		}
		if err := table.ReplaceRow(row.Key, row); err != nil {
			return nil, fmt.Errorf("update: %w", err)
		}
	}
	updated := len(rows)

	return &Result{Message: fmt.Sprintf("%d row(s) updated.", updated), RowsAffected: updated}, nil
}

func (vm *VM) execBegin() (*Result, error) {
	if vm.inTransaction {
		return nil, fmt.Errorf("cannot start a transaction within a transaction")
	}

	if err := vm.pager.BeginTransaction(); err != nil {
		return nil, fmt.Errorf("begin transaction: %w", err)
	}

	vm.inTransaction = true
	vm.txTableState = make(map[string]*txTableSnap)
	for name, t := range vm.tables {
		vm.txTableState[name] = &txTableSnap{
			table:     t,
			rootPage:  t.RootPage,
			nextRowID: t.NextRowID,
		}
	}

	return &Result{Message: "Transaction started."}, nil
}

func (vm *VM) execCommit() (*Result, error) {
	if !vm.inTransaction {
		return nil, fmt.Errorf("no transaction in progress")
	}

	if err := vm.pager.CommitTransaction(); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}

	vm.inTransaction = false
	vm.txTableState = nil
	return &Result{Message: "Transaction committed."}, nil
}

func (vm *VM) execRollback() (*Result, error) {
	if !vm.inTransaction {
		return nil, fmt.Errorf("no transaction in progress")
	}

	if err := vm.pager.RollbackTransaction(); err != nil {
		return nil, fmt.Errorf("rollback: %w", err)
	}

	// Restore table metadata
	restoredTables := make(map[string]*storage.Table)
	for name, snap := range vm.txTableState {
		t := snap.table // vm.tables may no longer hold it after DROP TABLE
		t.RootPage = snap.rootPage
		t.NextRowID = snap.nextRowID
		restoredTables[name] = t
	}
	vm.tables = restoredTables

	vm.inTransaction = false
	vm.txTableState = nil
	return &Result{Message: "Transaction rolled back."}, nil
}
