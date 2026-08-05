package runner

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"

	_ "github.com/microsoft/go-mssqldb"

	"github.com/felenko/uitest/internal/core/session"
)

// sqlConn returns the shared *sql.DB for session.database, opening it (and
// verifying it with a ping) on first use. Subsequent commands reuse the same
// pool for the rest of the run; it is closed once in Run's cleanup.
func (r *Runner) sqlConn(ctx context.Context) (*sql.DB, error) {
	if r.sqlDB != nil {
		return r.sqlDB, nil
	}
	db := r.sess.Session.Database
	if db == nil {
		return nil, fmt.Errorf("session.database is not configured")
	}
	driver := db.Driver
	if driver == "" {
		driver = "mssql"
	}
	if driver != "mssql" {
		return nil, fmt.Errorf("unsupported database driver %q (only mssql is supported)", driver)
	}

	dsn := r.mssqlDSN(db)
	conn, err := sql.Open("sqlserver", dsn)
	if err != nil {
		return nil, fmt.Errorf("opening database connection: %w", err)
	}
	timeout := db.Timeout.Or(15 * time.Second)
	pctx, cancel := context.WithTimeout(ctx, r.scale(timeout))
	defer cancel()
	if err := conn.PingContext(pctx); err != nil {
		conn.Close()
		return nil, fmt.Errorf("connecting to database: %w", err)
	}
	r.sqlDB = conn
	return conn, nil
}

// mssqlDSN builds an ADO-style connection string for github.com/microsoft/go-mssqldb.
// The ADO style (semicolon key=value) handles a `host\instance` server value
// natively, unlike the sqlserver:// URL form which needs it split out.
func (r *Runner) mssqlDSN(db *session.Database) string {
	server := r.bag.Expand(db.Server)
	database := r.bag.Expand(db.Database)
	user := r.bag.Expand(db.User)
	password := r.bag.Expand(db.Password)

	encrypt := db.Encrypt
	if encrypt == "" {
		// Most test targets are a local/LAN SQL Server instance without a
		// configured TLS certificate; default to the setting that actually
		// connects rather than failing out of the box on encrypt.
		encrypt = "disable"
	}
	trustCert := encrypt != "disable"
	if db.TrustServerCertificate != nil {
		trustCert = *db.TrustServerCertificate
	}

	var b strings.Builder
	fmt.Fprintf(&b, "server=%s;", server)
	if database != "" {
		fmt.Fprintf(&b, "database=%s;", database)
	}
	if user != "" {
		fmt.Fprintf(&b, "user id=%s;", user)
	}
	if password != "" {
		fmt.Fprintf(&b, "password=%s;", password)
	}
	fmt.Fprintf(&b, "encrypt=%s;", encrypt)
	fmt.Fprintf(&b, "trustservercertificate=%v;", trustCert)
	fmt.Fprintf(&b, "connection timeout=%d;", int(r.scale(db.Timeout.Or(15*time.Second)).Seconds()))
	return b.String()
}

// sqlParams binds cmd.Params (with ${var} expansion) as named SQL parameters
// so values are never string-concatenated into the query text.
func (r *Runner) sqlParams(cmd *session.Command) []any {
	if len(cmd.Params) == 0 {
		return nil
	}
	args := make([]any, 0, len(cmd.Params))
	for name, val := range cmd.Params {
		args = append(args, sql.Named(name, r.bag.Expand(val)))
	}
	return args
}

// sqlRows executes cmd.Query and returns its columns and every row's values,
// each rendered as a string. Used by query_sql (scalar extraction) and
// assert_sql (deterministic checks).
func (r *Runner) sqlRows(ctx context.Context, cmd *session.Command) (columns []string, rows [][]string, err error) {
	db, err := r.sqlConn(ctx)
	if err != nil {
		return nil, nil, err
	}
	query := r.bag.Expand(cmd.Query)
	timeout := r.scale(cmd.Timeout.Or(15 * time.Second))
	qctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	res, err := db.QueryContext(qctx, query, r.sqlParams(cmd)...)
	if err != nil {
		return nil, nil, fmt.Errorf("sql query: %w", err)
	}
	defer res.Close()

	columns, err = res.Columns()
	if err != nil {
		return nil, nil, fmt.Errorf("sql query: %w", err)
	}

	for res.Next() {
		raw := make([]any, len(columns))
		ptrs := make([]any, len(columns))
		for i := range raw {
			ptrs[i] = &raw[i]
		}
		if err := res.Scan(ptrs...); err != nil {
			return nil, nil, fmt.Errorf("sql query: scanning row: %w", err)
		}
		row := make([]string, len(columns))
		for i, v := range raw {
			row[i] = sqlValueToString(v)
		}
		rows = append(rows, row)
	}
	if err := res.Err(); err != nil {
		return nil, nil, fmt.Errorf("sql query: %w", err)
	}
	return columns, rows, nil
}

// sqlValueToString renders a scanned column value for comparisons/storage.
func sqlValueToString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case []byte:
		return string(t)
	case string:
		return t
	case time.Time:
		return t.Format(time.RFC3339)
	case bool:
		return strconv.FormatBool(t)
	default:
		return fmt.Sprint(t)
	}
}

// sqlColumnIndex resolves which column a scalar check/store should read:
// the named `column` if given, else the first column.
func sqlColumnIndex(columns []string, column string) (int, error) {
	if column == "" {
		if len(columns) == 0 {
			return -1, fmt.Errorf("query returned no columns")
		}
		return 0, nil
	}
	for i, c := range columns {
		if strings.EqualFold(c, column) {
			return i, nil
		}
	}
	return -1, fmt.Errorf("column %q not found in result (have: %s)", column, strings.Join(columns, ", "))
}

// executeQuerySQL implements the query_sql action: run a SELECT and,
// if `store` is set, capture the chosen column of the first row into a
// variable. It is an error to request `store` when the query returns no rows.
func (r *Runner) executeQuerySQL(ctx context.Context, cmd *session.Command) error {
	columns, rows, err := r.sqlRows(ctx, cmd)
	if err != nil {
		return err
	}
	if cmd.Store == "" {
		return nil
	}
	if len(rows) == 0 {
		return fmt.Errorf("query_sql: no rows returned by query")
	}
	idx, err := sqlColumnIndex(columns, cmd.Column)
	if err != nil {
		return fmt.Errorf("query_sql: %w", err)
	}
	value := rows[0][idx]
	r.bag.Set(cmd.Store, value)
	r.logf("info", "query_sql stored %s=%q", cmd.Store, value)
	return nil
}

// executeSQLExec implements the execute_sql action: run a non-query
// statement (INSERT/UPDATE/DELETE/DDL). If `store` is set, the number of
// rows affected is captured as a string.
func (r *Runner) executeSQLExec(ctx context.Context, cmd *session.Command) error {
	db, err := r.sqlConn(ctx)
	if err != nil {
		return err
	}
	query := r.bag.Expand(cmd.Query)
	timeout := r.scale(cmd.Timeout.Or(15 * time.Second))
	ectx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	res, err := db.ExecContext(ectx, query, r.sqlParams(cmd)...)
	if err != nil {
		return fmt.Errorf("execute_sql: %w", err)
	}
	if cmd.Store != "" {
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("execute_sql: rows affected: %w", err)
		}
		value := strconv.FormatInt(n, 10)
		r.bag.Set(cmd.Store, value)
		r.logf("info", "execute_sql stored %s=%q", cmd.Store, value)
	}
	return nil
}

// checkSQL implements the assert_sql deterministic check: run a SELECT and
// evaluate rowCount/equals/contains against it (mirroring checkElement's
// combine-and-AND shape); when none of those are given, it falls back to a
// plain "rows returned" existence check.
func (r *Runner) checkSQL(ctx context.Context, cmd *session.Command) (bool, string, string, error) {
	columns, rows, err := r.sqlRows(ctx, cmd)
	if err != nil {
		return false, "", "", err
	}

	verdict := true
	var checks []string
	var val string
	haveVal := false

	if cmd.RowCount != nil {
		checks = append(checks, fmt.Sprintf("rowCount == %d", *cmd.RowCount))
		verdict = verdict && len(rows) == *cmd.RowCount
	}
	if cmd.Equals != "" || cmd.Contains != "" {
		haveVal = true
		if len(rows) > 0 {
			idx, err := sqlColumnIndex(columns, cmd.Column)
			if err != nil {
				return false, "", "", fmt.Errorf("assert_sql: %w", err)
			}
			val = rows[0][idx]
		}
	}
	if cmd.Equals != "" {
		exp := r.bag.Expand(cmd.Equals)
		checks = append(checks, fmt.Sprintf("value == %q", exp))
		verdict = verdict && len(rows) > 0 && val == exp
	}
	if cmd.Contains != "" {
		sub := r.bag.Expand(cmd.Contains)
		checks = append(checks, fmt.Sprintf("value contains %q", sub))
		verdict = verdict && len(rows) > 0 && strings.Contains(val, sub)
	}
	if len(checks) == 0 {
		checks = append(checks, "rows returned")
		verdict = len(rows) > 0
	}

	question := fmt.Sprintf("query [%s]", strings.Join(checks, ", "))
	observed := fmt.Sprintf("%d row(s)", len(rows))
	if haveVal {
		observed += fmt.Sprintf(", value=%q", val)
	}
	return verdict, question, observed, nil
}

// closeSQL closes the shared database connection, if one was opened.
func (r *Runner) closeSQL() {
	if r.sqlDB != nil {
		r.sqlDB.Close()
		r.sqlDB = nil
	}
}
