package storage

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/gofiber/fiber/v2/log"
)

// The data lives in two directories with the same layout:
//
//   - staging is where CI/CD and operators write changes.
//   - prod is the last staging content that was validated and served. Only the
//     server writes it, by copying staging to prod.tmp, validating that copy, and
//     swapping it into place.
//
// Validating the copy rather than staging itself means an edit landing mid-reload
// can never reach prod unvalidated.

// promoteMu serializes promotions, which share the prod.tmp working directory.
var promoteMu sync.Mutex

// stagingRejected is set when the last attempt to roll staging to prod failed,
// meaning the server serves older data than staging holds.
var stagingRejected atomic.Bool

// StagingRejected reports whether the last startup or reload rejected staging.
func StagingRejected() bool {
	return stagingRejected.Load()
}

// Validate loads the inputs in dir with the acceptance rule of a reload, without
// changing anything on disk or in memory.
func Validate(cfg StorageConfig, dir, label string) error {
	_, err := loadAccepted(cfg, os.DirFS(dir), label)
	return err
}

// Startup rolls staging to prod and serves it. When staging is rejected it falls
// back to prod, the last data that passed validation, so a broken edit followed by a
// reboot cannot take the server down. It fails only if neither can be loaded.
func Startup(cfg StorageConfig) error {
	restoreProd(cfg.ProdDir)

	snap, err := promote(cfg)
	if err == nil {
		stagingRejected.Store(false)
		activate(snap)
		return nil
	}
	stagingRejected.Store(true)
	log.Errorf("Staging rejected at startup, falling back to prod: %v", err)

	snap, prodErr := loadAccepted(cfg, os.DirFS(cfg.ProdDir), "prod")
	if prodErr != nil {
		return fmt.Errorf("neither staging (%v) nor prod (%v) could be loaded", err, prodErr)
	}
	activate(snap)
	log.Warnf("Serving prod from %s; fix staging and reload", cfg.ProdDir)
	return nil
}

// Reload rolls staging to prod and serves it. A rejected staging leaves prod and
// the served data untouched.
func Reload(cfg StorageConfig) error {
	snap, err := promote(cfg)
	if err != nil {
		stagingRejected.Store(true)
		log.Errorf("Reload rejected, still serving the previous data: %v", err)
		return err
	}
	stagingRejected.Store(false)
	activate(snap)
	log.Info("Reload completed: staging rolled to prod")
	return nil
}

// promote copies staging to prod.tmp, validates the copy and swaps it into prod.
// It returns the snapshot loaded from the new prod content.
func promote(cfg StorageConfig) (*snapshot, error) {
	promoteMu.Lock()
	defer promoteMu.Unlock()

	tmp := cfg.ProdDir + ".tmp"
	if err := os.RemoveAll(tmp); err != nil {
		return nil, fmt.Errorf("clean %s: %w", tmp, err)
	}
	if err := copyInputs(cfg, os.DirFS(cfg.StagingDir), tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return nil, fmt.Errorf("staging is incomplete: %w", err)
	}

	snap, err := loadAccepted(cfg, os.DirFS(tmp), "staging")
	if err != nil {
		_ = os.RemoveAll(tmp)
		return nil, err
	}

	if err := swapDir(tmp, cfg.ProdDir); err != nil {
		_ = os.RemoveAll(tmp)
		return nil, fmt.Errorf("roll staging to prod: %w", err)
	}
	return snap, nil
}

// copyInputs copies the zones file, the routes file, the PAC directory and the
// default PAC from src into dst, keeping the relative layout.
func copyInputs(cfg StorageConfig, src fs.FS, dst string) error {
	files := []string{cfg.IPMapFile, cfg.RouteMapFile, cfg.DefaultPACFile}
	err := fs.WalkDir(src, cfg.PACRoot, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			files = append(files, name)
		}
		return nil
	})
	if err != nil {
		return err
	}

	for _, name := range files {
		if err := copyFile(src, name, filepath.Join(dst, filepath.FromSlash(name))); err != nil {
			return err
		}
	}
	return nil
}

// copyFile copies one file and syncs it, so a crash right after the directory
// swap cannot leave prod with truncated files.
func copyFile(src fs.FS, name, dst string) error {
	data, err := fs.ReadFile(src, name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}

	f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// swapDir replaces dst with src. dst is moved aside to dst.old first, because a
// directory cannot be renamed over an existing one. A crash between the two
// renames leaves only dst.old, which restoreProd moves back on the next start.
func swapDir(src, dst string) error {
	old := dst + ".old"
	if err := os.RemoveAll(old); err != nil {
		return err
	}
	if err := os.Rename(dst, old); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Rename(src, dst); err != nil {
		// Put the previous prod back so the server keeps a valid fallback.
		_ = os.Rename(old, dst)
		return err
	}
	if err := os.RemoveAll(old); err != nil {
		log.Warnf("Unable to remove previous prod copy %s: %v", old, err)
	}
	return nil
}

// restoreProd recovers from a crash in the middle of swapDir.
func restoreProd(dir string) {
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		return
	}
	if _, err := os.Stat(dir + ".old"); err != nil {
		return
	}
	if err := os.Rename(dir+".old", dir); err != nil {
		log.Errorf("Unable to restore %s from %s.old: %v", dir, dir, err)
		return
	}
	log.Warnf("Restored %s from an interrupted reload", dir)
}
