package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Backup and restore (phase 4.5): the backup is a consistent copy of the whole database (VACUUM INTO),
// taken without stopping the server. Restore replaces the content of each table with the backup's, in one
// transaction, without restarting: the backup is first brought to this version's schema (migrations), then checked.

// ErrBadBackup: the file is not a usable Kinoria backup.
var ErrBadBackup = errors.New("ce fichier n'est pas une sauvegarde de Kinoria (ou elle ne contient aucun administrateur)")

// Backup writes a copy of the database to path (which must not exist).
func (s *Store) Backup(ctx context.Context, path string) error {
	_, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, path)
	return err
}

// Restore replaces all data with that of the backup at path.
func (s *Store) Restore(ctx context.Context, path string) error {
	// A Kinoria database has no views and only the search index's triggers (ftsTriggers): a file containing others
	// could run SQL during the migrations or the copy. It is rejected before any opening in write mode.
	if err := plainBackup(ctx, path); err != nil {
		return err
	}
	// The backup is opened with this code: migrations applied, schema identical to the live database.
	bk, err := Open(path)
	if err != nil {
		return ErrBadBackup // file unreadable as a Kinoria SQLite database
	}
	var admins int
	err = bk.db.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE is_admin = 1`).Scan(&admins)
	bk.Close()
	if err != nil || admins == 0 {
		return ErrBadBackup
	}

	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	// Foreign keys suspended during the copy (tables are filled in any order).
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return err
	}
	defer conn.ExecContext(context.Background(), `PRAGMA foreign_keys = ON`)
	if _, err := conn.ExecContext(ctx, `ATTACH DATABASE ? AS bk`, path); err != nil {
		return err
	}
	defer conn.ExecContext(context.Background(), `DETACH DATABASE bk`)

	tables, err := tableNames(ctx, conn, "main")
	if err != nil {
		return err
	}
	inBackup, err := tableNames(ctx, conn, "bk")
	if err != nil {
		return err
	}
	has := map[string]bool{}
	for _, t := range inBackup {
		has[t] = true
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, t := range tables {
		if ftsTable(t) {
			continue // the search index is rebuilt from the restored titles below
		}
		// Table names read from the database's own sqlite_master, quoted.
		q := `"` + strings.ReplaceAll(t, `"`, `""`) + `"`
		if _, err := tx.ExecContext(ctx, `DELETE FROM main.`+q); err != nil { // #nosec G202 -- internal table name
			return fmt.Errorf("vidage de %s : %w", t, err)
		}
		if !has[t] {
			continue
		}
		cols, err := commonColumns(ctx, tx, t)
		if err != nil {
			return err
		}
		if len(cols) == 0 {
			continue
		}
		list := strings.Join(cols, ", ")
		if _, err := tx.ExecContext(ctx, `INSERT INTO main.`+q+` (`+list+`) SELECT `+list+` FROM bk.`+q); err != nil { // #nosec G202 -- internal names
			return fmt.Errorf("copie de %s : %w", t, err)
		}
	}
	// Sign-ins and invitations of the time stay in the backup: they may have been closed, revoked or used since.
	for _, q := range []string{`DELETE FROM main.sessions`, `DELETE FROM main.invites`} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO main.titles_fts (titles_fts) VALUES ('rebuild')`); err != nil {
		return fmt.Errorf("index de recherche : %w", err)
	}
	return tx.Commit()
}

// plainBackup checks, read-only and without trusting the schema, that the backup contains only
// tables and indexes.
func plainBackup(ctx context.Context, path string) error {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=trusted_schema(0)")
	if err != nil {
		return ErrBadBackup
	}
	defer db.Close()
	known := map[string]bool{}
	for _, t := range ftsTriggers {
		known[strings.Replace(t, "IF NOT EXISTS ", "", 1)] = true
	}
	rows, err := db.QueryContext(ctx, `SELECT type, coalesce(sql, '') FROM sqlite_master WHERE type IN ('trigger', 'view')`)
	if err != nil {
		return ErrBadBackup
	}
	defer rows.Close()
	for rows.Next() {
		var kind, def string
		if err := rows.Scan(&kind, &def); err != nil || kind != "trigger" || !known[def] {
			return ErrBadBackup // a view, or a trigger that is not exactly one of the search index's
		}
	}
	if rows.Err() != nil {
		return ErrBadBackup
	}
	return nil
}

// tableNames lists the tables of a database ("main" or the attached backup "bk"), excluding SQLite's internal tables.
func tableNames(ctx context.Context, conn *sql.Conn, schema string) ([]string, error) {
	if schema != "main" && schema != "bk" {
		return nil, fmt.Errorf("schéma inattendu : %s", schema)
	}
	rows, err := conn.QueryContext(ctx, `SELECT name FROM `+schema+`.sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`) // #nosec G202 -- fixed schema
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// commonColumns returns the (quoted) columns of a table present both in the database and in the
// backup, in the database's order.
func commonColumns(ctx context.Context, tx *sql.Tx, table string) ([]string, error) {
	cols := func(schema string) ([]string, error) {
		rows, err := tx.QueryContext(ctx, `SELECT name FROM pragma_table_info(?, ?)`, table, schema)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				return nil, err
			}
			out = append(out, n)
		}
		return out, rows.Err()
	}
	mainCols, err := cols("main")
	if err != nil {
		return nil, err
	}
	bkCols, err := cols("bk")
	if err != nil {
		return nil, err
	}
	in := map[string]bool{}
	for _, c := range bkCols {
		in[c] = true
	}
	var out []string
	for _, c := range mainCols {
		if in[c] {
			out = append(out, `"`+strings.ReplaceAll(c, `"`, `""`)+`"`)
		}
	}
	return out, nil
}
