package main

import (
	"encoding/csv"
	"fmt"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/sirupsen/logrus"
)

// ResultRecord holds one test result for persistence and stats.
type ResultRecord struct {
	Timestamp time.Time
	Model     string
	Mode      string
	Success   bool
	LatencyMs int64
}

// ResultStore manages in-memory statistics and optional CSV file logging.
type ResultStore struct {
	mu      sync.RWMutex
	records []ResultRecord
	csvW    *csv.Writer
	csvFile *os.File
}

// Global store instance shared across CLI and API modes.
var globalStore = &ResultStore{}

// InitStore opens (or creates) a CSV file for persistent result logging.
// Pass an empty path to skip file logging (in-memory only).
func InitStore(csvPath string) error {
	if csvPath == "" {
		return nil
	}

	f, err := os.OpenFile(csvPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return fmt.Errorf("无法打开结果日志文件 %s: %w", csvPath, err)
	}

	globalStore.csvFile = f
	globalStore.csvW = csv.NewWriter(f)

	// Write header only for new (empty) files
	fi, _ := f.Stat()
	if fi.Size() == 0 {
		_ = globalStore.csvW.Write([]string{"timestamp", "model", "mode", "success", "latency_ms"})
		globalStore.csvW.Flush()
	}

	logrus.Infof("结果日志文件已开启: %s", csvPath)
	return nil
}

// Record saves one test result to memory and CSV (if configured).
func (s *ResultStore) Record(model, mode string, success bool, latencyMs int64) {
	rec := ResultRecord{
		Timestamp: time.Now(),
		Model:     model,
		Mode:      mode,
		Success:   success,
		LatencyMs: latencyMs,
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.records = append(s.records, rec)

	if s.csvW != nil {
		_ = s.csvW.Write([]string{
			rec.Timestamp.Format(time.RFC3339),
			model,
			mode,
			strconv.FormatBool(success),
			strconv.FormatInt(latencyMs, 10),
		})
		s.csvW.Flush()
	}
}

// ModeStats holds aggregate statistics for one captcha mode.
type ModeStats struct {
	Total      int     `json:"total"`
	Success    int     `json:"success"`
	SuccessRate float64 `json:"success_rate"`
	AvgLatency float64 `json:"avg_latency_ms"`
}

// Stats returns aggregated statistics grouped by mode.
func (s *ResultStore) Stats() map[string]ModeStats {
	s.mu.RLock()
	defer s.mu.RUnlock()

	agg := make(map[string]*struct {
		total, success int
		totalLatency   int64
	})

	for _, rec := range s.records {
		if agg[rec.Mode] == nil {
			agg[rec.Mode] = &struct{ total, success int; totalLatency int64 }{}
		}
		agg[rec.Mode].total++
		agg[rec.Mode].totalLatency += rec.LatencyMs
		if rec.Success {
			agg[rec.Mode].success++
		}
	}

	result := make(map[string]ModeStats)
	for mode, a := range agg {
		rate := 0.0
		avgLat := 0.0
		if a.total > 0 {
			rate = float64(a.success) / float64(a.total) * 100.0
			avgLat = float64(a.totalLatency) / float64(a.total)
		}
		result[mode] = ModeStats{
			Total:       a.total,
			Success:     a.success,
			SuccessRate: rate,
			AvgLatency:  avgLat,
		}
	}
	return result
}

// Close flushes and closes the CSV file.
func (s *ResultStore) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.csvW != nil {
		s.csvW.Flush()
	}
	if s.csvFile != nil {
		_ = s.csvFile.Close()
	}
}
