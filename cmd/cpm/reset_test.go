package main

import (
	"path/filepath"
	"testing"

	"cpm/internal/auth"
	"cpm/internal/db"
	"cpm/internal/models"
)

func TestResetPassword(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CPM_DATA_DIR", dir)

	sqlDB, err := db.Open(filepath.Join(dir, "cpm.db"))
	if err != nil {
		t.Fatal(err)
	}
	hash, _ := auth.HashPassword("old-password")
	admin := models.User{Email: "admin@example.com", PasswordHash: hash, IsAdmin: true}
	if err := models.NewStore(sqlDB).SaveUser(&admin); err != nil {
		t.Fatal(err)
	}
	sqlDB.Close()

	if code := resetPassword([]string{"admin@example.com", "new-password-1"}); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	if code := resetPassword([]string{"nobody@example.com", "new-password-1"}); code != 1 {
		t.Fatalf("unknown user: exit code %d, want 1", code)
	}
	if code := resetPassword([]string{"admin@example.com", "short"}); code != 1 {
		t.Fatalf("short password: exit code %d, want 1", code)
	}

	sqlDB, err = db.Open(filepath.Join(dir, "cpm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	u, err := models.NewStore(sqlDB).GetUserByEmail("admin@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if !auth.CheckPassword(u.PasswordHash, "new-password-1") {
		t.Fatal("password was not reset")
	}
	if !u.IsAdmin {
		t.Fatal("user lost admin rights")
	}
}
