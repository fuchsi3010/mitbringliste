package main

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

var validBackupName = regexp.MustCompile(`^mitbringliste-\d{8}-\d{6}(?:-[a-z0-9-]+)?\.db$`)

type BackupInfo struct {
	Name      string `json:"name"`
	SizeBytes int64  `json:"size_bytes"`
	CreatedAt string `json:"created_at"`
}

// BackupManager creates atomic, WAL-safe SQLite hot backups using VACUUM INTO,
// verifies each backup with PRAGMA integrity_check, enforces retention, and supports
// transactional restore via ATTACH DATABASE.
type BackupManager struct {
	mu        sync.Mutex
	store     *Store
	dir       string
	interval  time.Duration
	retention int
	logger    *slog.Logger
	metrics   *Metrics
}

func NewBackupManager(store *Store, dir string, interval time.Duration, retention int, logger *slog.Logger, metrics *Metrics) (*BackupManager, error) {
	if retention < 1 {
		retention = 1
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("create backup dir: %w", err)
	}
	bm := &BackupManager{
		store:     store,
		dir:       dir,
		interval:  interval,
		retention: retention,
		logger:    logger,
		metrics:   metrics,
	}
	// Seed last-backup metric from existing files on boot.
	if list, err := bm.List(); err == nil && len(list) > 0 {
		if ts, err := time.Parse(time.RFC3339, list[0].CreatedAt); err == nil {
			metrics.lastBackupUnix.Store(ts.Unix())
			metrics.lastBackupBytes.Store(list[0].SizeBytes)
		}
	}
	return bm, nil
}

func (bm *BackupManager) StartScheduler(ctx context.Context) {
	if bm.interval <= 0 {
		bm.logger.Info("backup_scheduler_disabled")
		return
	}
	bm.logger.Info("backup_scheduler_started", "dir", bm.dir, "interval", bm.interval.String(), "retention", bm.retention)

	// Take an initial backup if none exists yet.
	if list, err := bm.List(); err == nil && len(list) == 0 {
		if info, err := bm.Create("init"); err != nil {
			bm.logger.Error("backup_failed", "reason", "init", "error", err)
		} else {
			bm.logger.Info("backup_created", "reason", "init", "file", info.Name, "size_bytes", info.SizeBytes)
		}
	}

	go func() {
		ticker := time.NewTicker(bm.interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				info, err := bm.Create("auto")
				if err != nil {
					bm.logger.Error("backup_failed", "reason", "auto", "error", err)
					continue
				}
				bm.logger.Info("backup_created", "reason", "auto", "file", info.Name, "size_bytes", info.SizeBytes)
			}
		}
	}()
}

func (bm *BackupManager) Create(tag string) (BackupInfo, error) {
	bm.mu.Lock()
	defer bm.mu.Unlock()

	stamp := time.Now().UTC().Format("20060102-150405")
	suffix := ""
	if tag != "" {
		cleanTag := strings.Map(func(r rune) rune {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
				return r
			}
			return -1
		}, strings.ToLower(tag))
		if cleanTag != "" {
			suffix = "-" + cleanTag
		}
	}
	name := fmt.Sprintf("mitbringliste-%s%s.db", stamp, suffix)
	finalPath := filepath.Join(bm.dir, name)
	tmpPath := finalPath + ".tmp"
	_ = os.Remove(tmpPath)

	if err := bm.store.VacuumInto(tmpPath); err != nil {
		_ = os.Remove(tmpPath)
		bm.metrics.RecordBackup(false, 0)
		return BackupInfo{}, fmt.Errorf("vacuum into backup: %w", err)
	}

	if err := verifySQLiteIntegrity(tmpPath); err != nil {
		_ = os.Remove(tmpPath)
		bm.metrics.RecordBackup(false, 0)
		return BackupInfo{}, fmt.Errorf("backup integrity check failed: %w", err)
	}

	if err := os.Chmod(tmpPath, 0o600); err != nil {
		_ = os.Remove(tmpPath)
		bm.metrics.RecordBackup(false, 0)
		return BackupInfo{}, err
	}

	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		bm.metrics.RecordBackup(false, 0)
		return BackupInfo{}, err
	}

	st, err := os.Stat(finalPath)
	if err != nil {
		bm.metrics.RecordBackup(false, 0)
		return BackupInfo{}, err
	}

	bm.metrics.RecordBackup(true, st.Size())
	// Restore takes a pre-restore backup before reading its source; pruning
	// here could delete that very source. The next regular backup prunes.
	if tag != "pre-restore" {
		bm.pruneLocked()
	}

	return BackupInfo{
		Name:      name,
		SizeBytes: st.Size(),
		CreatedAt: st.ModTime().UTC().Format(time.RFC3339),
	}, nil
}

func (bm *BackupManager) List() ([]BackupInfo, error) {
	entries, err := os.ReadDir(bm.dir)
	if err != nil {
		return nil, err
	}
	out := make([]BackupInfo, 0)
	for _, e := range entries {
		if e.IsDir() || !validBackupName.MatchString(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, BackupInfo{
			Name:      e.Name(),
			SizeBytes: info.Size(),
			CreatedAt: info.ModTime().UTC().Format(time.RFC3339),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Name > out[j].Name
	})
	return out, nil
}

func (bm *BackupManager) ResolvePath(name string) (string, error) {
	if !validBackupName.MatchString(name) {
		return "", fmt.Errorf("invalid backup name")
	}
	full := filepath.Join(bm.dir, name)
	st, err := os.Stat(full)
	if err != nil || st.IsDir() {
		return "", os.ErrNotExist
	}
	return full, nil
}

// Restore validates the backup file, creates an automatic pre-restore safety backup,
// and replaces live tables transactionally via ATTACH DATABASE.
func (bm *BackupManager) Restore(name string) (safetyBackup BackupInfo, err error) {
	targetPath, err := bm.ResolvePath(name)
	if err != nil {
		return BackupInfo{}, err
	}
	if err := verifySQLiteIntegrity(targetPath); err != nil {
		return BackupInfo{}, fmt.Errorf("backup file corrupted: %w", err)
	}

	safetyBackup, err = bm.Create("pre-restore")
	if err != nil {
		return BackupInfo{}, fmt.Errorf("create pre-restore safety backup: %w", err)
	}

	bm.mu.Lock()
	defer bm.mu.Unlock()

	if err := bm.store.RestoreFromFile(targetPath); err != nil {
		return safetyBackup, fmt.Errorf("restore database: %w", err)
	}
	return safetyBackup, nil
}

func (bm *BackupManager) pruneLocked() {
	list, err := bm.List()
	if err != nil || len(list) <= bm.retention {
		return
	}
	for _, old := range list[bm.retention:] {
		if err := os.Remove(filepath.Join(bm.dir, old.Name)); err == nil {
			bm.logger.Info("backup_pruned", "file", old.Name)
		}
	}
}

func verifySQLiteIntegrity(path string) error {
	dsn := fmt.Sprintf("file:%s?mode=ro&_pragma=busy_timeout(3000)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return err
	}
	defer db.Close()

	var result string
	if err := db.QueryRow(`PRAGMA integrity_check`).Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return fmt.Errorf("integrity_check returned %q", result)
	}
	return nil
}
