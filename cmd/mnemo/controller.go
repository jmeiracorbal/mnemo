package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/internal/events"
	"github.com/jmeiracorbal/mnemo/v2/internal/store"
)

// runControllerPreflight checks the live controller owned by the installed
// binary before the installer replaces it.
func runControllerPreflight() error {
	storeConfig, err := store.DefaultConfig()
	if err != nil {
		return err
	}
	cfg, err := events.LoadActiveConfig(storeConfig.DataDir)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return events.CheckUpgradeReady(ctx, cfg)
}

// runControllerVerify is called by install.sh after a managed-service restart.
// It verifies the restarted controller without committing user work under the fence.
func runControllerVerify() error {
	storeConfig, err := store.DefaultConfig()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var lastErr error
	for {
		cfg, loadErr := events.LoadActiveConfig(storeConfig.DataDir)
		if loadErr != nil {
			lastErr = loadErr
		} else if err := events.VerifyUpgrade(ctx, cfg); err == nil {
			return nil
		} else {
			lastErr = err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("controller verification failed: %v: %w", lastErr, ctx.Err())
		case <-time.After(300 * time.Millisecond):
		}
	}
}

const orphanedSessionSweepInterval = 5 * time.Minute


// runControllerStop is invoked by the installer before a SQLite recovery point
// is created. The old controller exits, releasing the database and WAL.
func runControllerStop() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	return stopControllerService(home)
}
