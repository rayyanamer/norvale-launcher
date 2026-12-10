package launcher

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const userAgent = "NorvaleLauncher/" + AppVersion + " (https://github.com/rayyanamer/norvale-launcher)"

type DownloadTask struct {
	URL   string
	Path  string
	SHA1  string
	Size  int64
	Label string
}

func defaultHTTPClient() *http.Client {
	transport, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return &http.Client{Timeout: 3 * time.Minute}
	}
	cloned := transport.Clone()
	cloned.MaxIdleConns = 128
	cloned.MaxIdleConnsPerHost = 32
	cloned.MaxConnsPerHost = 32
	return &http.Client{Transport: cloned, Timeout: 3 * time.Minute}
}

// RunDownloads downloads independent tasks in parallel. One slow or failed file
// never cancels unrelated verified downloads. Each individual file is retried;
// valid cached files return immediately. Any incomplete work is reported after
// all independent work has had a chance to finish.
func RunDownloads(ctx context.Context, client *http.Client, tasks []DownloadTask, phase, instanceID string, emit func(Progress)) error {
	return RunDownloadsWithWorkers(ctx, client, tasks, phase, instanceID, emit, 0)
}

func RunDownloadsWithWorkers(ctx context.Context, client *http.Client, tasks []DownloadTask, phase, instanceID string, emit func(Progress), workersOverride int) error {
	if len(tasks) == 0 {
		return nil
	}
	if client == nil {
		client = defaultHTTPClient()
	}
	if emit == nil {
		emit = func(Progress) {}
	}

	unique := make(map[string]DownloadTask, len(tasks))
	ordered := make([]DownloadTask, 0, len(tasks))
	for _, task := range tasks {
		if task.Path == "" {
			continue
		}
		if task.Label == "" {
			task.Label = filepath.Base(task.Path)
		}
		if existing, ok := unique[task.Path]; ok {
			if existing.SHA1 == "" && task.SHA1 != "" {
				existing.SHA1 = task.SHA1
				unique[task.Path] = existing
			}
			continue
		}
		unique[task.Path] = task
		ordered = append(ordered, task)
	}
	if len(ordered) == 0 {
		return nil
	}

	total := len(ordered)
	current := 0
	var mu sync.Mutex
	var errOnce sync.Once
	var firstErr error

	report := func(task DownloadTask, err error) {
		mu.Lock()
		current++
		snapshotCurrent := current
		errText := ""
		if err != nil {
			errText = err.Error()
		}
		progress := Progress{
			Phase:      phase,
			Message:    task.Label,
			Current:    snapshotCurrent,
			Total:      total,
			Percent:    float64(snapshotCurrent) / float64(total) * 100,
			InstanceID: instanceID,
			Error:      errText,
		}
		mu.Unlock()
		emit(progress)
		if err != nil {
			errOnce.Do(func() { firstErr = err })
		}
	}

	workers := runtime.NumCPU()
	if workers < 4 {
		workers = 4
	}
	if workers > 24 {
		workers = 24
	}
	if workersOverride > 0 {
		workers = workersOverride
	}
	if workers < 1 {
		workers = 1
	}
	if workers > 32 {
		workers = 32
	}
	if workers > len(ordered) {
		workers = len(ordered)
	}

	jobs := make(chan DownloadTask)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for task := range jobs {
				if err := ctx.Err(); err != nil {
					report(task, err)
					continue
				}
				err := downloadFile(ctx, client, task)
				if err != nil {
					report(task, fmt.Errorf("%s: %w", task.Label, err))
					continue
				}
				report(task, nil)
			}
		}()
	}

sendLoop:
	for _, task := range ordered {
		select {
		case jobs <- task:
		case <-ctx.Done():
			break sendLoop
		}
	}
	close(jobs)
	wg.Wait()

	if firstErr != nil {
		return firstErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return nil
}

func downloadFile(ctx context.Context, client *http.Client, task DownloadTask) error {
	if verifySHA1(task.Path, task.SHA1) {
		return nil
	}
	if task.URL == "" {
		if info, err := os.Stat(task.Path); err == nil && !info.IsDir() && info.Size() > 0 && task.SHA1 == "" {
			return nil
		}
		return fmt.Errorf("no download URL and no valid cached file")
	}

	const attempts = 3
	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		lastErr = downloadFileOnce(ctx, client, task)
		if lastErr == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if attempt == attempts || !retryableDownloadError(lastErr) {
			return lastErr
		}
		delay := time.Duration(attempt) * 750 * time.Millisecond
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return lastErr
}

func retryableDownloadError(err error) bool {
	if err == nil {
		return false
	}
	if err == context.Canceled || strings.Contains(strings.ToLower(err.Error()), "context canceled") {
		return false
	}
	message := strings.ToLower(err.Error())
	// Permanent client errors need correction; server throttling/timeouts and
	// temporary server failures can succeed on another attempt.
	for _, permanent := range []string{"http 400", "http 401", "http 403", "http 404", "http 410", "http 422"} {
		if strings.Contains(message, permanent) {
			return false
		}
	}
	return true
}

func downloadFileOnce(ctx context.Context, client *http.Client, task DownloadTask) error {
	if err := os.MkdirAll(filepath.Dir(task.Path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(task.Path), ".norvale-download-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, task.URL, nil)
	if err != nil {
		tmp.Close()
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := client.Do(req)
	if err != nil {
		tmp.Close()
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		tmp.Close()
		return fmt.Errorf("download returned HTTP %s", resp.Status)
	}

	if _, err := io.Copy(tmp, resp.Body); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}

	if task.SHA1 != "" {
		actual, err := SHA1File(tmpName)
		if err != nil {
			return err
		}
		if !strings.EqualFold(actual, strings.ToLower(strings.TrimSpace(task.SHA1))) {
			return fmt.Errorf("SHA-1 mismatch: expected %s, got %s", task.SHA1, actual)
		}
	} else {
		info, err := os.Stat(tmpName)
		if err != nil {
			return err
		}
		if info.Size() == 0 {
			return fmt.Errorf("downloaded file is empty")
		}
	}

	if _, err := os.Stat(task.Path); err == nil {
		if err := os.Remove(task.Path); err != nil {
			return err
		}
	}
	if err := os.Rename(tmpName, task.Path); err != nil {
		return err
	}
	return nil
}

func fetchURL(ctx context.Context, client *http.Client, url string, maxBytes int64) ([]byte, error) {
	if client == nil {
		client = defaultHTTPClient()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %s", resp.Status)
	}
	if maxBytes <= 0 {
		maxBytes = 32 << 20
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("response exceeds %d bytes", maxBytes)
	}
	return data, nil
}
