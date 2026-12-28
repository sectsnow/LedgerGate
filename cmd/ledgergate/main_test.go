package main

import (
	"database/sql"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"ledgergate/internal/backup"
)

func TestRestorePasswordFilePreservesWhitespace(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "source.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE accounts (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	const password = "  demo password\t "
	archive, err := backup.Encrypt(map[string][]byte{
		"ledgergate.db": content, "master.key": []byte(base64.RawURLEncoding.EncodeToString(make([]byte, 32))),
		"admin-password": []byte("example-password"),
	}, password)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "backup.lgb")
	if err := os.WriteFile(file, archive, 0600); err != nil {
		t.Fatal(err)
	}
	args := os.Args
	defer func() { os.Args = args }()
	for name, ending := range map[string]string{"none": "", "LF": "\n", "CRLF": "\r\n"} {
		t.Run(name, func(t *testing.T) {
			pass := filepath.Join(t.TempDir(), "password.txt")
			if err := os.WriteFile(pass, []byte(password+ending), 0600); err != nil {
				t.Fatal(err)
			}
			os.Args = []string{"ledgergate", "restore", "--file", file, "--password-file", pass, "--data-dir", filepath.Join(dir, name)}
			if err := run(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
