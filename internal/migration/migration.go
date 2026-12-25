package migration

import (
	"database/sql"
	"embed"
	"fmt"

	"github.com/pressly/goose/v3"
)

// このフォルダの *.sql を実行ファイルの中に埋め込む。
// SQL のファイルを別に配らなくても、実行ファイル1つでテーブルを作れる。
//
//go:embed *.sql
var embedMigrations embed.FS

// MigrateTables は、まだ当たっていない migration を番号順に当てる（Goose）。
//
// どこまで当てたかは goose_db_version テーブルに残るので、何度呼んでも同じ結果になる。
// テーブルを作り変えるときは、前の SQL を書き換えず、新しい番号の SQL を足す。
func MigrateTables(db *sql.DB) error {
	goose.SetBaseFS(embedMigrations)

	if err := goose.SetDialect("mysql"); err != nil {
		return fmt.Errorf("set dialect: %w", err)
	}

	if err := goose.Up(db, "."); err != nil {
		return fmt.Errorf("up migration: %w", err)
	}

	return nil
}
