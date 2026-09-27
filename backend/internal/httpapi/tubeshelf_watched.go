package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"time"
)

// Watched-state sync with TubeShelf is built to heal itself:
//
//   - State is a grow-only set of video ids, so every step is idempotent and
//     overlapping or repeated syncs converge instead of conflicting.
//   - Each run recomputes what's missing on both sides from scratch (pull
//     TubeShelf's set, add what's new here, then push only what TubeShelf
//     lacks), so a run that failed or stopped halfway is simply completed by
//     the next one - there's no cursor or queue that could get out of sync.
//   - Pushes go in chunks, and each request is retried with backoff on
//     transient failures (network errors, timeouts, 408/429/5xx).
//   - It runs on every scheduler tick for every configured user, independent
//     of subscription sync, plus on every manual pull/push.

const (
	watchedPushChunkSize  = 1000
	watchedRequestRetries = 3
)

// watchedRetryBaseDelay is the first backoff delay; later attempts double it.
// A variable so tests can shorten it.
var watchedRetryBaseDelay = 500 * time.Millisecond

type tubeShelfWatchedSummary struct {
	// Remote is how many videos TubeShelf had marked watched.
	Remote int `json:"remote"`
	// PulledNew is how many of those were new to SubRelay.
	PulledNew int `json:"pulledNew"`
	// Pushed is how many videos SubRelay sent that TubeShelf didn't have.
	Pushed int `json:"pushed"`
	// PushedNew is how many TubeShelf reported as newly marked.
	PushedNew int `json:"pushedNew"`
	// Total is SubRelay's watched count after the sync.
	Total int `json:"total"`
}

type watchedSyncStatus struct {
	At      time.Time                `json:"at"`
	Status  string                   `json:"status"` // "ok" or "error"
	Error   string                   `json:"error,omitempty"`
	Summary *tubeShelfWatchedSummary `json:"summary,omitempty"`
}

// syncTubeShelfWatchedIfEnabled runs a two-way watched sync for one user's
// TubeShelf connector (no-op if they turned watched sync off) and records
// the outcome for the status endpoint. The summary is returned even on
// error, describing whatever completed.
func (s *Server) syncTubeShelfWatchedIfEnabled(ctx context.Context, endpoint string, config tubeShelfUserConfig) (*tubeShelfWatchedSummary, error) {
	if !config.SyncWatched {
		return nil, nil
	}

	lockValue, _ := s.watchedSyncLocks.LoadOrStore(endpoint, &sync.Mutex{})
	lock := lockValue.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()

	summary, err := s.syncTubeShelfWatched(ctx, endpoint, config.APIKey)
	status := &watchedSyncStatus{At: time.Now().UTC(), Status: "ok", Summary: &summary}
	if err != nil {
		status.Status = "error"
		status.Error = err.Error()
	}
	s.lastWatchedSync.Store(status)
	return &summary, err
}

func (s *Server) syncTubeShelfWatched(ctx context.Context, endpoint, apiKey string) (tubeShelfWatchedSummary, error) {
	var summary tubeShelfWatchedSummary

	remote, err := fetchTubeShelfWatchedIDs(ctx, endpoint, apiKey)
	if err != nil {
		return summary, err
	}
	summary.Remote = len(remote)

	if summary.PulledNew, err = s.store.AddWatchedVideoIDs(ctx, remote, "tubeshelf"); err != nil {
		return summary, fmt.Errorf("failed to save watched videos: %w", err)
	}

	local, err := s.store.ListWatchedVideoIDs(ctx)
	if err != nil {
		return summary, fmt.Errorf("failed to load watched videos: %w", err)
	}
	summary.Total = len(local)

	remoteSet := make(map[string]struct{}, len(remote))
	for _, id := range remote {
		remoteSet[id] = struct{}{}
	}
	missing := make([]string, 0)
	for _, id := range local {
		if _, ok := remoteSet[id]; !ok {
			missing = append(missing, id)
		}
	}

	for start := 0; start < len(missing); start += watchedPushChunkSize {
		end := min(start+watchedPushChunkSize, len(missing))
		added, err := pushTubeShelfWatchedIDs(ctx, endpoint, apiKey, missing[start:end])
		if err != nil {
			return summary, fmt.Errorf("sent %d of %d videos to TubeShelf, the rest will be retried on the next sync: %w", start, len(missing), err)
		}
		summary.Pushed += end - start
		summary.PushedNew += added
	}
	return summary, nil
}

// isRetryableTubeShelfError reports whether a failed request might succeed
// if tried again: network trouble, timeouts, rate limiting, server errors.
// Auth, not-found, and bad-request answers won't change on retry.
func isRetryableTubeShelfError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	var statusErr *tubeShelfStatusError
	if errors.As(err, &statusErr) {
		code := statusErr.StatusCode
		return code == http.StatusRequestTimeout || code == http.StatusTooManyRequests || code >= 500
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	return errors.Is(err, errTubeShelfUnreachable) || errors.Is(err, io.ErrUnexpectedEOF)
}

var errTubeShelfUnreachable = errors.New("failed to reach tubeshelf")

// withTubeShelfRetry runs attempt up to watchedRequestRetries times, backing
// off between tries, as long as the failure looks transient.
func withTubeShelfRetry[T any](ctx context.Context, attempt func() (T, error)) (T, error) {
	var result T
	var err error
	delay := watchedRetryBaseDelay
	for try := 1; try <= watchedRequestRetries; try++ {
		result, err = attempt()
		if err == nil || !isRetryableTubeShelfError(err) || try == watchedRequestRetries {
			return result, err
		}
		select {
		case <-ctx.Done():
			return result, ctx.Err()
		case <-time.After(delay):
		}
		delay *= 2
	}
	return result, err
}

func doTubeShelfWatchedRequest(ctx context.Context, method, endpoint, apiKey string, body []byte) ([]byte, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, tubeShelfBaseURL(endpoint)+"/api/watched", reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "subrelay/1.0")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	setTubeShelfAuth(req, apiKey)

	resp, err := tubeShelfHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errTubeShelfUnreachable, err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxSyncAPIPayloadSize))
	if err != nil {
		return nil, fmt.Errorf("%w: incomplete response: %v", errTubeShelfUnreachable, err)
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, &tubeShelfStatusError{StatusCode: http.StatusNotFound, msg: "this TubeShelf version has no watched-videos API (update TubeShelf)"}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, tubeShelfHTTPError("watched sync", resp.StatusCode, resp.Status, respBody, apiKey)
	}
	return respBody, nil
}

// fetchTubeShelfWatchedIDs reads the video ids TubeShelf has marked watched.
// It accepts the id-only shape ({"videoIds": [...]}) and older object shapes.
func fetchTubeShelfWatchedIDs(ctx context.Context, endpoint, apiKey string) ([]string, error) {
	return withTubeShelfRetry(ctx, func() ([]string, error) {
		body, err := doTubeShelfWatchedRequest(ctx, http.MethodGet, endpoint, apiKey, nil)
		if err != nil {
			return nil, err
		}
		ids, _, err := parseWatchedVideoIDs(body)
		if err != nil {
			return nil, fmt.Errorf("tubeshelf returned an unexpected watched-videos response")
		}
		return ids, nil
	})
}

// pushTubeShelfWatchedIDs marks videos watched on TubeShelf (additive on its
// side) and returns how many were new there.
func pushTubeShelfWatchedIDs(ctx context.Context, endpoint, apiKey string, ids []string) (int, error) {
	payload, err := json.Marshal(map[string]any{"videoIds": ids})
	if err != nil {
		return 0, fmt.Errorf("failed to prepare watched payload")
	}
	return withTubeShelfRetry(ctx, func() (int, error) {
		body, err := doTubeShelfWatchedRequest(ctx, http.MethodPut, endpoint, apiKey, payload)
		if err != nil {
			return 0, err
		}
		var result struct {
			Added int `json:"added"`
		}
		_ = json.Unmarshal(body, &result)
		return result.Added, nil
	})
}
