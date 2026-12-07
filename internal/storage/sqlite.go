package storage

import (
	"database/sql"
	"net/url"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// OperationTimeout bounds the time a request may spend queued for the writer
// and executing its transaction.
const OperationTimeout = 3 * time.Second

// Open connects to a SQLite file. The driver applies the per-connection settings
// and starts write transactions in IMMEDIATE mode, before authorization reads.
func Open(path string, create bool) (*sql.DB, error) {
	mode := "rw"
	if create {
		mode = "rwc"
	}
	params := url.Values{
		"mode":    {mode},
		"_pragma": {"busy_timeout(1000)", "foreign_keys(ON)", "journal_mode(WAL)", "synchronous(FULL)"},
		"_txlock": {"immediate"},
	}
	dsn := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: params.Encode()}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}
