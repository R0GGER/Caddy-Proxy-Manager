package main

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"cpm/internal/auth"
	"cpm/internal/config"
	"cpm/internal/db"
	"cpm/internal/models"
)

const resetUsage = `Usage: cpm reset-password <email> [new password]

Without a new password a random one is generated and printed.
Without an email address the administrators are listed.`

// resetPassword sets a new password for a user directly in the database, for
// when no administrator can log in anymore.
func resetPassword(args []string) int {
	if len(args) > 2 || (len(args) > 0 && (args[0] == "-h" || args[0] == "--help")) {
		fmt.Fprintln(os.Stderr, resetUsage)
		return 2
	}
	if err := runResetPassword(args); err != nil {
		fmt.Fprintf(os.Stderr, "reset-password: %v\n", err)
		return 1
	}
	return 0
}

func runResetPassword(args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	dbPath := filepath.Join(cfg.DataDir, "cpm.db")
	if err := migrateLegacyDB(filepath.Join(cfg.DataDir, "scpm.db"), dbPath); err != nil {
		return fmt.Errorf("database: %w", err)
	}
	if _, err := os.Stat(dbPath); err != nil {
		return fmt.Errorf("no database found at %s", dbPath)
	}
	sqlDB, err := db.Open(dbPath)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer sqlDB.Close()
	store := models.NewStore(sqlDB)

	if len(args) == 0 {
		users, err := store.ListUsers()
		if err != nil {
			return err
		}
		fmt.Println(resetUsage)
		fmt.Println()
		fmt.Println("Administrators:")
		for _, u := range users {
			if u.IsAdmin {
				fmt.Println("  " + u.Email)
			}
		}
		return nil
	}

	email := strings.TrimSpace(args[0])
	user, err := store.GetUserByEmail(email)
	if errors.Is(err, models.ErrNotFound) {
		return fmt.Errorf("no user with email %q (run without arguments to list the administrators)", email)
	}
	if err != nil {
		return err
	}

	st, err := store.GetSettings()
	if err != nil {
		return err
	}
	policy := auth.PolicyOf(st)
	password, generated := "", false
	if len(args) == 2 {
		password = args[1]
	} else {
		generated = true
		for password == "" || policy.Check(password) != nil {
			buf := make([]byte, max(12, policy.MinLength))
			if _, err := rand.Read(buf); err != nil {
				return err
			}
			password = base64.RawURLEncoding.EncodeToString(buf)[:max(16, policy.MinLength)]
		}
	}
	if err := policy.Check(password); err != nil {
		return err
	}

	if user.PasswordHash, err = auth.HashPassword(password); err != nil {
		return err
	}
	if err := store.SaveUser(&user); err != nil {
		return err
	}
	if generated {
		fmt.Printf("New password for %s: %s\n", user.Email, password)
	} else {
		fmt.Printf("Password for %s has been reset.\n", user.Email)
	}
	return nil
}
