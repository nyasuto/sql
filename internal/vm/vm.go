package vm

import (
	"errors"
	"fmt"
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
	pager    *storage.Pager
	tables   map[string]*storage.Table
	nextPage uint32 // next available page number

	// Transaction state
	inTransaction bool
	txNextPage    uint32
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
		pager:    pager,
		tables:   make(map[string]*storage.Table),
		nextPage: 1, // page 0 is reserved for the catalog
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

	entries, nextPage, err := storage.DeserializeCatalog(page)
	if err != nil {
		return err
	}

	vm.nextPage = nextPage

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

	return storage.SerializeCatalog(page, entries, vm.nextPage)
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

	// Splits allocate pages straight from the pager, so vm.nextPage alone may
	// point at a page that already holds another table's rows.
	rootPage := max(vm.nextPage, vm.pager.NumPages())
	vm.nextPage = rootPage + 1

	table, err := storage.InitTable(schema, vm.pager, rootPage)
	if err != nil {
		return nil, fmt.Errorf("init table: %w", err)
	}

	vm.tables[name] = table

	if err := vm.saveCatalog(); err != nil {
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
			val, err := evalLiteral(stmt.Values[i], schema.Columns[colIdx].Type)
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
			val, err := evalLiteral(expr, schema.Columns[i].Type)
			if err != nil {
				return nil, err
			}
			row.Values[i] = val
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

	// Try primary key point lookup optimization
	if key, ok := extractPrimaryKeyEquals(schema, stmt.Where); ok {
		row, err := table.FindRowByKey(key)
		if err != nil {
			// Key not found — return empty result
			return &Result{Columns: outputCols}, nil
		}
		rows := []*storage.Row{row}
		rows = applyLimitOffset(rows, stmt.Limit, stmt.Offset)
		return &Result{Columns: outputCols, Values: projectRows(rows, colIndices)}, nil
	}

	// Try primary key range scan optimization
	if minKey, maxKey, remaining, ok := extractPrimaryKeyRange(schema, stmt.Where); ok {
		rangeRows, err := table.ScanRowsInRange(minKey, maxKey)
		if err != nil {
			return nil, fmt.Errorf("range scan: %w", err)
		}

		var matchedRows []*storage.Row
		for _, row := range rangeRows {
			if remaining != nil {
				match, err := evalWhere(schema, row, remaining)
				if err != nil {
					return nil, err
				}
				if !match {
					continue
				}
			}
			matchedRows = append(matchedRows, row)
		}

		if len(stmt.OrderBy) > 0 {
			if err := sortRows(schema, matchedRows, stmt.OrderBy); err != nil {
				return nil, err
			}
		}

		matchedRows = applyLimitOffset(matchedRows, stmt.Limit, stmt.Offset)

		return &Result{Columns: outputCols, Values: projectRows(matchedRows, colIndices)}, nil
	}

	// Scan all rows
	allRows, err := table.ScanRows()
	if err != nil {
		return nil, fmt.Errorf("scan: %w", err)
	}

	// Filter and collect matched rows
	var matchedRows []*storage.Row
	for _, row := range allRows {
		if stmt.Where != nil {
			match, err := evalWhere(schema, row, stmt.Where)
			if err != nil {
				return nil, err
			}
			if !match {
				continue
			}
		}
		matchedRows = append(matchedRows, row)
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
	schema := table.Schema

	// Scan all rows and apply WHERE filter
	allRows, err := table.ScanRows()
	if err != nil {
		return nil, fmt.Errorf("scan: %w", err)
	}

	var matchedRows []*storage.Row
	for _, row := range allRows {
		if stmt.Where != nil {
			match, err := evalWhere(schema, row, stmt.Where)
			if err != nil {
				return nil, err
			}
			if !match {
				continue
			}
		}
		matchedRows = append(matchedRows, row)
	}

	// Compute each aggregate column
	var colNames []string
	var values []any

	for _, col := range stmt.Columns {
		fn, ok := col.(*compiler.FunctionCallExpr)
		if !ok {
			return nil, fmt.Errorf("mixed aggregate and non-aggregate columns are not supported")
		}

		funcName := strings.ToUpper(fn.Name)

		switch funcName {
		case "COUNT":
			colNames = append(colNames, fmt.Sprintf("COUNT(%s)", formatFuncArgs(fn.Args)))
			values = append(values, int64(len(matchedRows)))

		case "MIN":
			if len(fn.Args) != 1 {
				return nil, fmt.Errorf("MIN requires exactly 1 argument")
			}
			colIdx, err := resolveAggColumn(schema, fn.Args[0])
			if err != nil {
				return nil, err
			}
			colNames = append(colNames, fmt.Sprintf("MIN(%s)", schema.Columns[colIdx].Name))
			val, err := computeMinMax(matchedRows, colIdx, false)
			if err != nil {
				return nil, err
			}
			values = append(values, val)

		case "MAX":
			if len(fn.Args) != 1 {
				return nil, fmt.Errorf("MAX requires exactly 1 argument")
			}
			colIdx, err := resolveAggColumn(schema, fn.Args[0])
			if err != nil {
				return nil, err
			}
			colNames = append(colNames, fmt.Sprintf("MAX(%s)", schema.Columns[colIdx].Name))
			val, err := computeMinMax(matchedRows, colIdx, true)
			if err != nil {
				return nil, err
			}
			values = append(values, val)

		case "SUM":
			if len(fn.Args) != 1 {
				return nil, fmt.Errorf("SUM requires exactly 1 argument")
			}
			colIdx, err := resolveAggColumn(schema, fn.Args[0])
			if err != nil {
				return nil, err
			}
			colNames = append(colNames, fmt.Sprintf("SUM(%s)", schema.Columns[colIdx].Name))
			val := computeSum(matchedRows, colIdx)
			if len(matchedRows) == 0 {
				values = append(values, nil)
			} else {
				values = append(values, val)
			}

		case "AVG":
			if len(fn.Args) != 1 {
				return nil, fmt.Errorf("AVG requires exactly 1 argument")
			}
			colIdx, err := resolveAggColumn(schema, fn.Args[0])
			if err != nil {
				return nil, err
			}
			colNames = append(colNames, fmt.Sprintf("AVG(%s)", schema.Columns[colIdx].Name))
			if len(matchedRows) == 0 {
				values = append(values, nil)
			} else {
				sum := computeSum(matchedRows, colIdx)
				values = append(values, float64(sum)/float64(len(matchedRows)))
			}

		default:
			return nil, fmt.Errorf("unknown aggregate function: %s", funcName)
		}
	}

	return &Result{
		Columns: colNames,
		Values:  [][]any{values},
	}, nil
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

func computeMinMax(rows []*storage.Row, colIdx int, isMax bool) (any, error) {
	if len(rows) == 0 {
		return nil, nil
	}

	best := rows[0].Values[colIdx]
	for _, row := range rows[1:] {
		cmp, err := compareValues(row.Values[colIdx], best)
		if err != nil {
			return nil, err
		}
		if (isMax && cmp > 0) || (!isMax && cmp < 0) {
			best = row.Values[colIdx]
		}
	}
	return resultValue(best), nil
}

func computeSum(rows []*storage.Row, colIdx int) int64 {
	var sum int64
	for _, row := range rows {
		sum += int64(row.Values[colIdx].IntVal)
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
			cmp, _ := compareValues(rows[i].Values[c.idx], rows[j].Values[c.idx])
			if cmp == 0 {
				continue
			}
			if c.desc {
				return cmp > 0
			}
			return cmp < 0
		}
		return false
	})
	return nil
}

// extractPrimaryKeyEquals checks if the WHERE clause is a simple equality
// condition on the primary key column (e.g., "id = 42"). Returns the key
// value and true if optimizable, otherwise false.
func extractPrimaryKeyEquals(schema *storage.Schema, where compiler.Expression) (uint32, bool) {
	if schema.PrimaryKey < 0 {
		return 0, false
	}
	if where == nil {
		return 0, false
	}

	bin, ok := where.(*compiler.BinaryExpr)
	if !ok || bin.Op != compiler.TokenEquals {
		return 0, false
	}

	pkColName := strings.ToLower(schema.Columns[schema.PrimaryKey].Name)

	// Check "column = literal" or "literal = column"
	if key, ok := matchPKEquality(pkColName, bin.Left, bin.Right); ok {
		return key, true
	}
	if key, ok := matchPKEquality(pkColName, bin.Right, bin.Left); ok {
		return key, true
	}

	return 0, false
}

// matchPKEquality checks if colExpr is the primary key column and valExpr is
// an integer literal. Returns the key value if matched.
func matchPKEquality(pkColName string, colExpr, valExpr compiler.Expression) (uint32, bool) {
	ident, ok := colExpr.(*compiler.IdentExpr)
	if !ok || strings.ToLower(ident.Name) != pkColName {
		return 0, false
	}
	lit, ok := valExpr.(*compiler.IntegerLiteral)
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseInt(lit.Value, 10, 32)
	if err != nil || n < 0 {
		return 0, false
	}
	return uint32(n), true
}

// extractPrimaryKeyRange detects WHERE clauses that contain range conditions
// on the primary key (e.g., "id >= 10 AND id <= 20"). Returns (minKey, maxKey,
// remaining WHERE clause, true) if optimizable. The remaining clause contains
// any non-PK conditions that still need to be evaluated.
func extractPrimaryKeyRange(schema *storage.Schema, where compiler.Expression) (uint32, uint32, compiler.Expression, bool) {
	if schema.PrimaryKey < 0 || where == nil {
		return 0, 0, nil, false
	}

	pkColName := strings.ToLower(schema.Columns[schema.PrimaryKey].Name)

	var minKey *uint32
	var maxKey *uint32
	var remaining []compiler.Expression

	// Collect conditions from top-level AND chain
	conditions := flattenAnd(where)

	for _, cond := range conditions {
		bin, ok := cond.(*compiler.BinaryExpr)
		if !ok {
			remaining = append(remaining, cond)
			continue
		}

		if key, bound := matchPKBound(pkColName, bin); bound != "" {
			switch bound {
			case "min":
				if minKey == nil || key > *minKey {
					minKey = &key
				}
			case "max":
				if maxKey == nil || key < *maxKey {
					maxKey = &key
				}
			}
		} else {
			remaining = append(remaining, cond)
		}
	}

	if minKey == nil || maxKey == nil {
		return 0, 0, nil, false
	}
	if *minKey > *maxKey {
		return 0, 0, nil, false
	}

	var remainExpr compiler.Expression
	for _, r := range remaining {
		if remainExpr == nil {
			remainExpr = r
		} else {
			remainExpr = &compiler.BinaryExpr{Left: remainExpr, Op: compiler.TokenAnd, Right: r}
		}
	}

	return *minKey, *maxKey, remainExpr, true
}

// flattenAnd extracts all conditions from a top-level AND chain.
func flattenAnd(expr compiler.Expression) []compiler.Expression {
	bin, ok := expr.(*compiler.BinaryExpr)
	if !ok || bin.Op != compiler.TokenAnd {
		return []compiler.Expression{expr}
	}
	return append(flattenAnd(bin.Left), flattenAnd(bin.Right)...)
}

// matchPKBound checks if a binary expression is a bound condition on the primary key.
// Returns the key value and "min" for >= / >, "max" for <= / <, or "" if not a PK bound.
func matchPKBound(pkColName string, bin *compiler.BinaryExpr) (uint32, string) {
	// Check "col op lit"
	if key, bound := matchPKBoundDir(pkColName, bin.Left, bin.Right, bin.Op); bound != "" {
		return key, bound
	}
	// Check "lit op col" (reversed)
	if key, bound := matchPKBoundDir(pkColName, bin.Right, bin.Left, flipOp(bin.Op)); bound != "" {
		return key, bound
	}
	return 0, ""
}

func matchPKBoundDir(pkColName string, colExpr, valExpr compiler.Expression, op compiler.TokenType) (uint32, string) {
	ident, ok := colExpr.(*compiler.IdentExpr)
	if !ok || strings.ToLower(ident.Name) != pkColName {
		return 0, ""
	}
	lit, ok := valExpr.(*compiler.IntegerLiteral)
	if !ok {
		return 0, ""
	}
	n, err := strconv.ParseInt(lit.Value, 10, 32)
	if err != nil || n < 0 {
		return 0, ""
	}
	key := uint32(n)

	switch op {
	case compiler.TokenGTEq: // col >= val → min bound
		return key, "min"
	case compiler.TokenGT: // col > val → min bound (val+1)
		return key + 1, "min"
	case compiler.TokenLTEq: // col <= val → max bound
		return key, "max"
	case compiler.TokenLT: // col < val → max bound (val-1)
		if key == 0 {
			return 0, ""
		}
		return key - 1, "max"
	default:
		return 0, ""
	}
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

// evalLiteral evaluates a literal to be stored in a column of type colType.
// A value of the other type is converted if that loses nothing, as in SQLite.
func evalLiteral(expr compiler.Expression, colType string) (storage.Value, error) {
	var text string
	switch e := expr.(type) {
	case *compiler.IntegerLiteral:
		text = e.Value
	case *compiler.StringLiteral:
		text = e.Value
	case *compiler.NullLiteral:
		return storage.Value{Type: colType, IsNull: true}, nil
	default:
		return storage.Value{}, fmt.Errorf("unsupported value expression: %T", expr)
	}

	if colType == storage.ColumnTypeText {
		return storage.Value{Type: colType, StrVal: text}, nil
	}
	n, err := parseInteger(text)
	if err != nil {
		return storage.Value{}, err
	}
	return storage.Value{Type: colType, IntVal: n}, nil
}

func parseInteger(s string) (int32, error) {
	n, err := strconv.ParseInt(s, 10, 32)
	if errors.Is(err, strconv.ErrRange) {
		return 0, fmt.Errorf("integer out of range (32-bit): %s", s)
	}
	if err != nil {
		return 0, fmt.Errorf("invalid integer: %q", s)
	}
	return int32(n), nil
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
		leftVal, err := resolveValue(schema, row, e.Expr)
		if err != nil {
			return false, err
		}
		patVal, err := resolveValue(schema, row, e.Pattern)
		if err != nil {
			return false, err
		}
		if leftVal.IsNull || patVal.IsNull {
			return false, nil
		}
		var text, pattern string
		if leftVal.Type == storage.ColumnTypeText {
			text = leftVal.StrVal
		} else {
			text = fmt.Sprintf("%d", leftVal.IntVal)
		}
		if patVal.Type == storage.ColumnTypeText {
			pattern = patVal.StrVal
		} else {
			pattern = fmt.Sprintf("%d", patVal.IntVal)
		}
		matched := matchLike(text, pattern)
		if e.Not {
			return !matched, nil
		}
		return matched, nil
	case *compiler.IsNullExpr:
		val, err := resolveValue(schema, row, e.Expr)
		if err != nil {
			return false, err
		}
		return val.IsNull, nil
	case *compiler.IsNotNullExpr:
		val, err := resolveValue(schema, row, e.Expr)
		if err != nil {
			return false, err
		}
		return !val.IsNull, nil
	default:
		return false, fmt.Errorf("unsupported WHERE expression: %T", expr)
	}
}

func evalComparison(schema *storage.Schema, row *storage.Row, expr *compiler.BinaryExpr) (bool, error) {
	leftVal, err := resolveValue(schema, row, expr.Left)
	if err != nil {
		return false, err
	}
	rightVal, err := resolveValue(schema, row, expr.Right)
	if err != nil {
		return false, err
	}

	// SQL standard: any comparison with NULL yields false
	if leftVal.IsNull || rightVal.IsNull {
		return false, nil
	}

	cmp, err := compareValues(leftVal, rightVal)
	if err != nil {
		return false, err
	}

	switch expr.Op {
	case compiler.TokenEquals:
		return cmp == 0, nil
	case compiler.TokenNotEq:
		return cmp != 0, nil
	case compiler.TokenLT:
		return cmp < 0, nil
	case compiler.TokenGT:
		return cmp > 0, nil
	case compiler.TokenLTEq:
		return cmp <= 0, nil
	case compiler.TokenGTEq:
		return cmp >= 0, nil
	default:
		return false, fmt.Errorf("unsupported comparison operator")
	}
}

func resolveValue(schema *storage.Schema, row *storage.Row, expr compiler.Expression) (storage.Value, error) {
	switch e := expr.(type) {
	case *compiler.IdentExpr:
		idx := findColumn(schema, e.Name)
		if idx < 0 {
			return storage.Value{}, fmt.Errorf("unknown column %q", e.Name)
		}
		return row.Values[idx], nil
	case *compiler.IntegerLiteral:
		n, err := parseInteger(e.Value)
		if err != nil {
			return storage.Value{}, err
		}
		return storage.Value{Type: storage.ColumnTypeInt, IntVal: n}, nil
	case *compiler.StringLiteral:
		return storage.Value{Type: storage.ColumnTypeText, StrVal: e.Value}, nil
	case *compiler.NullLiteral:
		return storage.Value{IsNull: true}, nil
	default:
		return storage.Value{}, fmt.Errorf("unsupported expression in comparison: %T", expr)
	}
}

// matchLike implements SQL LIKE pattern matching.
// '%' matches zero or more characters, '_' matches exactly one character.
// SQLite LIKE is case-insensitive for ASCII by default.
func matchLike(text, pattern string) bool {
	textLower := strings.ToLower(text)
	patLower := strings.ToLower(pattern)
	return matchLikeRec(textLower, patLower)
}

func matchLikeRec(text, pattern string) bool {
	for len(pattern) > 0 {
		switch pattern[0] {
		case '%':
			// Skip consecutive '%'
			for len(pattern) > 0 && pattern[0] == '%' {
				pattern = pattern[1:]
			}
			if len(pattern) == 0 {
				return true
			}
			for i := 0; i <= len(text); i++ {
				if matchLikeRec(text[i:], pattern) {
					return true
				}
			}
			return false
		case '_':
			if len(text) == 0 {
				return false
			}
			text = text[1:]
			pattern = pattern[1:]
		default:
			if len(text) == 0 || text[0] != pattern[0] {
				return false
			}
			text = text[1:]
			pattern = pattern[1:]
		}
	}
	return len(text) == 0
}

func compareValues(a, b storage.Value) (int, error) {
	// NULL comparisons: NULL sorts lower than any value (for ORDER BY).
	// For WHERE equality/inequality, evalComparison will return false for any
	// comparison involving NULL, which matches SQL standard behavior.
	if a.IsNull && b.IsNull {
		return 0, nil
	}
	if a.IsNull {
		return -1, nil
	}
	if b.IsNull {
		return 1, nil
	}

	if a.Type == storage.ColumnTypeInt && b.Type == storage.ColumnTypeInt {
		if a.IntVal < b.IntVal {
			return -1, nil
		}
		if a.IntVal > b.IntVal {
			return 1, nil
		}
		return 0, nil
	}

	// Compare as strings for TEXT or mixed types
	sa := formatValue(a)
	sb := formatValue(b)
	if sa < sb {
		return -1, nil
	}
	if sa > sb {
		return 1, nil
	}
	return 0, nil
}

func (vm *VM) execDelete(stmt *compiler.DeleteStatement) (*Result, error) {
	name := strings.ToLower(stmt.TableName)
	table, exists := vm.tables[name]
	if !exists {
		return nil, fmt.Errorf("table %q does not exist", stmt.TableName)
	}

	schema := table.Schema

	// Collect keys to delete
	var keysToDelete []uint32

	// Try primary key point deletion optimization
	if stmt.Where != nil {
		if key, ok := extractPrimaryKeyEquals(schema, stmt.Where); ok {
			keysToDelete = append(keysToDelete, key)
		}
	}

	if len(keysToDelete) == 0 {
		// Full scan to find matching rows
		allRows, err := table.ScanRows()
		if err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}

		for _, row := range allRows {
			if stmt.Where != nil {
				match, err := evalWhere(schema, row, stmt.Where)
				if err != nil {
					return nil, err
				}
				if !match {
					continue
				}
			}
			keysToDelete = append(keysToDelete, row.Key)
		}
	}

	// Delete collected keys
	deleted := 0
	for _, key := range keysToDelete {
		if err := table.DeleteRowByKey(key); err == nil {
			deleted++
		}
	}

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
		expr   compiler.Expression
	}
	var sets []setEntry
	for _, sc := range stmt.SetClauses {
		idx := findColumn(schema, sc.Column)
		if idx < 0 {
			return nil, fmt.Errorf("unknown column %q in SET clause", sc.Column)
		}
		sets = append(sets, setEntry{colIdx: idx, expr: sc.Value})
	}

	// Collect rows to update
	type updateTarget struct {
		oldKey uint32
		row    *storage.Row
	}
	var targets []updateTarget

	allRows, err := table.ScanRows()
	if err != nil {
		return nil, fmt.Errorf("scan: %w", err)
	}

	for _, row := range allRows {
		if stmt.Where != nil {
			match, err := evalWhere(schema, row, stmt.Where)
			if err != nil {
				return nil, err
			}
			if !match {
				continue
			}
		}
		// Clone the row
		cloned := &storage.Row{Values: make([]storage.Value, len(row.Values))}
		copy(cloned.Values, row.Values)
		targets = append(targets, updateTarget{oldKey: row.Key, row: cloned})
	}

	// Apply updates
	updated := 0
	for _, t := range targets {
		// Apply SET values to the cloned row
		for _, s := range sets {
			val, err := evalLiteral(s.expr, schema.Columns[s.colIdx].Type)
			if err != nil {
				return nil, err
			}
			t.row.Values[s.colIdx] = val
		}

		if err := table.ReplaceRow(t.oldKey, t.row); err != nil {
			return nil, fmt.Errorf("update: %w", err)
		}
		updated++
	}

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
	vm.txNextPage = vm.nextPage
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

	// Restore VM state
	vm.nextPage = vm.txNextPage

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

func formatValue(v storage.Value) string {
	if v.IsNull {
		return ""
	}
	switch v.Type {
	case storage.ColumnTypeInt:
		return strconv.FormatInt(int64(v.IntVal), 10)
	case storage.ColumnTypeText:
		return v.StrVal
	default:
		return ""
	}
}
