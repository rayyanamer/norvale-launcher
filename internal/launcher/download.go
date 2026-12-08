package launcher

import (
	"context"
	"errors"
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
	return &http.Client{Timeout: 3 * time.Minute}
}

func RunDownloads(ctx context.Context, client *http.Client, tasks []DownloadTask, phase, instanceID string, emit func(Progress)) error {
	if len(tasks) == 0 {
		return nil
	}
	if client == nil {
		client = defaultHTTPClient()
	}
	if emit == nil {
		emit = func(Progress) {}
	}

	// Deduplicate destinations. Minecraft sometimes lists shared libraries twice;
	// downloading the same cache path concurrently would be wasteful and racy.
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

	report := func(task DownloadTask, done bool, err error) {
		mu.Lock()
		if done {
			current++
		}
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
	if workers > 16 {
		workers = 16
	}
	if workers > len(ordered) {
		workers = len(ordered)
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	jobs := make(chan DownloadTask)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for task := range jobs {
				if ctx.Err() != nil {
					// Do not mark skipped work as complete.
					continue
				}
				err := downloadFile(ctx, client, task)
				if err != nil && !errors.Is(err, context.Canceled) {
					report(task, true, fmt.Errorf("%s: %w", task.Label, err))
					cancel()
					continue
				}
				if err != nil {
					report(task, true, err)
					continue
				}
				report(task, true, nil)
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
	if err := ctx.Err(); err != nil && firstErr == nil {
		// A caller cancellation is meaningful; an internally cancelled context
		// after another download error is already represented by firstErr.
		if ctx.Err() == context.Canceled {
			select {
			case <-ctx.Done():
			default:
			}
		}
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

	// Rename only after the complete temporary file has passed verification.
	// Replace an invalid cached file only after a valid replacement exists.
	if _, err := os.Stat(task.Path); err == nil {
		if err := os.Remove(task.Path); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(task.Path), 0o755); err != nil {
		return err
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
