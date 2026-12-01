package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Sauvegarde et restauration (phase 4.5) : la sauvegarde est une copie cohérente de toute la base (VACUUM INTO),
// prise sans arrêter le serveur. La restauration remplace le contenu de chaque table par celui de la sauvegarde, d'un
// bloc, sans redémarrer : la sauvegarde est d'abord mise au schéma de cette version (migrations), puis vérifiée.

// ErrBadBackup : le fichier n'est pas une sauvegarde de Kinoria utilisable.
var ErrBadBackup = errors.New("ce fichier n'est pas une sauvegarde de Kinoria (ou elle ne contient aucun administrateur)")

// Backup écrit une copie de la base dans path (qui ne doit pas exister).
func (s *Store) Backup(ctx context.Context, path string) error {
	_, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, path)
	return err
}

// Restore remplace toutes les données par celles de la sauvegarde path.
func (s *Store) Restore(ctx context.Context, path string) error {
	// Une base de Kinoria n'a ni déclencheur ni vue : un fichier qui en contient pourrait exécuter du SQL pendant les
	// migrations ou la copie. Il est refusé avant toute ouverture en écriture.
	if err := plainBackup(ctx, path); err != nil {
		return err
	}
	// Ouverture de la sauvegarde avec ce code : migrations appliquées, schéma identique à la base en service.
	bk, err := Open(path)
	if err != nil {
		return ErrBadBackup // fichier illisible comme base SQLite de Kinoria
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
	// Clés étrangères suspendues le temps de la copie (les tables se remplissent dans un ordre quelconque).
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
		// Noms de tables lus dans sqlite_master de la base elle-même, mis entre guillemets.
		q := `"` + strings.ReplaceAll(t, `"`, `""`) + `"`
		if _, err := tx.ExecContext(ctx, `DELETE FROM main.`+q); err != nil { // #nosec G202 -- nom de table interne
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
		if _, err := tx.ExecContext(ctx, `INSERT INTO main.`+q+` (`+list+`) SELECT `+list+` FROM bk.`+q); err != nil { // #nosec G202 -- noms internes
			return fmt.Errorf("copie de %s : %w", t, err)
		}
	}
	return tx.Commit()
}

// plainBackup vérifie, en lecture seule et sans faire confiance au schéma, que la sauvegarde ne contient que des
// tables et des index.
func plainBackup(ctx context.Context, path string) error {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=trusted_schema(0)")
	if err != nil {
		return ErrBadBackup
	}
	defer db.Close()
	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type IN ('trigger', 'view')`).Scan(&n); err != nil || n > 0 {
		return ErrBadBackup
	}
	return nil
}

// tableNames liste les tables d'une base (« main » ou la sauvegarde attachée « bk »), hors tables internes de SQLite.
func tableNames(ctx context.Context, conn *sql.Conn, schema string) ([]string, error) {
	if schema != "main" && schema != "bk" {
		return nil, fmt.Errorf("schéma inattendu : %s", schema)
	}
	rows, err := conn.QueryContext(ctx, `SELECT name FROM `+schema+`.sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`) // #nosec G202 -- schéma fixe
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

// commonColumns renvoie les colonnes (entre guillemets) d'une table présentes à la fois dans la base et dans la
// sauvegarde, dans l'ordre de la base.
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
