package logger

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type Config struct {
	LogDir     string
	LogFile    string
	MaxSize    int
	MaxBackups int
	MaxAge     int
	Compress   bool
	Console    bool
}

func DefaultConfig() *Config {
	return &Config{
		LogDir:     "logs",
		LogFile:    "app.log",
		MaxSize:    100,
		MaxBackups: 10,
		MaxAge:     30, // 30 days
		Compress:   true,
		Console:    true,
	}
}

type DailyWriter struct {
	mu          sync.Mutex
	logDir      string
	logSuffix   string
	maxAge      int
	currentDate string
	file        *os.File
}

func NewDailyWriter(logDir, logSuffix string, maxAge int) *DailyWriter {
	return &DailyWriter{
		logDir:    logDir,
		logSuffix: logSuffix,
		maxAge:    maxAge,
	}
}

func getDateString() string {
	return time.Now().Format("20060102")
}

func (w *DailyWriter) getFilename(date string) string {
	return filepath.Join(w.logDir, fmt.Sprintf("%s-%s", date, w.logSuffix))
}

func (w *DailyWriter) Write(p []byte) (n int, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	currentDate := getDateString()

	if w.file == nil || w.currentDate != currentDate {
		if err := w.rotate(currentDate); err != nil {
			return 0, err
		}
	}

	return w.file.Write(p)
}

func (w *DailyWriter) rotate(newDate string) error {
	if w.file != nil {
		w.file.Close()
	}

	filename := w.getFilename(newDate)
	file, err := os.OpenFile(filename, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return fmt.Errorf("failed to open log file: %w", err)
	}

	w.file = file
	w.currentDate = newDate
	return nil
}

func (w *DailyWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.file != nil {
		return w.file.Close()
	}
	return nil
}

func (w *DailyWriter) Cleanup() error {
	if w.maxAge <= 0 {
		return nil
	}

	cutoff := time.Now().AddDate(0, 0, -w.maxAge)
	cutoffDate := cutoff.Format("20060102")

	entries, err := os.ReadDir(w.logDir)
	if err != nil {
		return fmt.Errorf("failed to read log directory: %w", err)
	}

	var deleted int
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}

		name := entry.Name()
		if !strings.HasSuffix(name, "-"+w.logSuffix) {
			continue
		}

		dateStr := strings.TrimSuffix(name, "-"+w.logSuffix)
		if len(dateStr) != 8 {
			continue
		}

		if dateStr < cutoffDate {
			path := filepath.Join(w.logDir, name)
			if err := os.Remove(path); err != nil {
				log.Printf("⚠️ Failed to remove log file: %s: %v", path, err)
			} else {
				deleted++
			}
		}
	}

	if deleted > 0 {
		log.Printf("🗑️ text %d text", deleted)
	}

	return nil
}

func (w *DailyWriter) ListLogFiles() ([]string, error) {
	entries, err := os.ReadDir(w.logDir)
	if err != nil {
		return nil, err
	}

	var files []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasSuffix(name, "-"+w.logSuffix) {
			files = append(files, filepath.Join(w.logDir, name))
		}
	}

	sort.Strings(files)
	return files, nil
}

func Setup(cfg *Config) error {
	if cfg == nil {
		cfg = DefaultConfig()
	}

	if err := os.MkdirAll(cfg.LogDir, 0755); err != nil {
		return fmt.Errorf("failed to create log directory: %w", err)
	}

	dailyWriter := NewDailyWriter(cfg.LogDir, cfg.LogFile, cfg.MaxAge)

	var writer io.Writer
	if cfg.Console {
		writer = io.MultiWriter(os.Stdout, dailyWriter)
	} else {
		writer = dailyWriter
	}

	log.SetOutput(writer)
	log.SetFlags(log.Ldate | log.Ltime | log.Lmicroseconds)

	currentFile := dailyWriter.getFilename(getDateString())
	log.Printf("📝 text")
	log.Printf("📂 text: %s", currentFile)
	log.Printf("📊 text: text, text %d text", cfg.MaxAge)

	go func() {
		if err := dailyWriter.Cleanup(); err != nil {
			log.Printf("⚠️ text: %v", err)
		}

		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()

		for range ticker.C {
			if err := dailyWriter.Cleanup(); err != nil {
				log.Printf("⚠️ text: %v", err)
			}
		}
	}()

	return nil
}
