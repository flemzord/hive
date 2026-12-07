package storage

import (
	"database/sql"
	"net/url"
	"path/filepath"
	"strings"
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
	db, err := sql.Open("sqlite", FileURI(path, params))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// FileURI encodes a local SQLite path and its connection parameters.
func FileURI(path string, params url.Values) string {
	volume := filepath.VolumeName(path)
	path = filepath.ToSlash(path)
	if volume != "" && !strings.HasPrefix(path, "/") {
		// A Windows drive is part of the path, not the URI authority.
		path = "/" + path
	}
	return (&url.URL{Scheme: "file", Path: path, RawQuery: params.Encode()}).String()
}
