package httpapi

import (
	"context"
	"log"
	"time"

	"github.com/samumatic/subrelay/backend/internal/model"
)

const (
	schedulerJobTubeShelf = "tubeshelf"

	// schedulerTick is how often the scheduler wakes up to check whether a
	// job is due. It is intentionally much shorter than the sync interval
	// itself so that an admin lowering syncIntervalMinutes takes effect
	// quickly, without needing a restart or a dynamic-reset channel.
	schedulerTick = time.Minute

	defaultSchedulerInterval = 30 * time.Minute
)

type syncRunStatus struct {
	LastRunAt  time.Time
	LastStatus string // "ok" or "error"
	LastError  string
}

// RunScheduler drives SubRelay's automatic, admin-configured sync interval
// (AppSettings.SyncIntervalMinutes) in the background. It re-reads settings
// on every tick, so interval and enable/disable changes apply live.
//
// Only connectors that need no user secret are eligible: today that's
// TubeShelf (URL only). Invidious pull/push requires a personal auth token
// that SubRelay deliberately never stores server-side, so it stays a
// manual, user-initiated action from the Connectors page and is not driven
// by this scheduler.
func (s *Server) RunScheduler(ctx context.Context) {
	ticker := time.NewTicker(schedulerTick)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.runDueSyncJobs(ctx)
		}
	}
}

func (s *Server) runDueSyncJobs(ctx context.Context) {
	settings, err := s.loadSettings(ctx)
	if err != nil {
		log.Printf("[scheduler] failed to load settings: %v", err)
		return
	}

	if !settings.EnableTubeShelfSync {
		return
	}

	interval := schedulerInterval(settings)
	if time.Since(s.getSyncRunStatus(schedulerJobTubeShelf).LastRunAt) < interval {
		return
	}

	s.runScheduledTubeShelfSync(ctx)
}

func (s *Server) runScheduledTubeShelfSync(ctx context.Context) {
	endpoints, err := s.auth.listEnabledTubeShelfEndpoints(ctx)
	if err != nil {
		s.recordSyncRunStatus(schedulerJobTubeShelf, err)
		log.Printf("[scheduler] failed to load tubeshelf-enabled users: %v", err)
		return
	}
	if len(endpoints) == 0 {
		// Nothing to do yet, but still mark the tick so we don't re-check
		// every minute once an interval has already elapsed.
		s.recordSyncRunStatus(schedulerJobTubeShelf, nil)
		return
	}

	var firstErr error
	synced := 0
	for _, target := range endpoints {
		rawEndpoint := target.Endpoint
		// Re-validate (scheme, format, and the same SSRF-safety checks the
		// interactive pull uses) rather than trusting the stored value
		// as-is - it was normalized by the frontend, not re-checked here.
		endpoint, err := resolveTubeShelfEndpoint(rawEndpoint, "")
		if err != nil {
			log.Printf("[scheduler] skipping invalid tubeshelf endpoint %q: %v", rawEndpoint, err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}

		// Automatic runs always merge additively - never replace - so an
		// unattended sync can only add channels, never silently delete a
		// user's subscriptions.
		// Watched state first and independently: it must keep converging
		// even while subscription pulls fail (and vice versa).
		if target.SyncWatched {
			config := tubeShelfUserConfig{APIKey: target.APIKey, SyncWatched: true}
			if _, err := s.syncTubeShelfWatchedIfEnabled(ctx, endpoint, config); err != nil {
				log.Printf("[scheduler] tubeshelf watched sync failed for %s: %v", endpoint, err)
			}
		}

		if _, err := s.pullTubeShelf(ctx, endpoint, target.APIKey, false); err != nil {
			log.Printf("[scheduler] tubeshelf pull failed for %s: %v", endpoint, err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		synced++
	}

	if firstErr != nil && synced == 0 {
		s.recordSyncRunStatus(schedulerJobTubeShelf, firstErr)
		return
	}

	log.Printf("[scheduler] tubeshelf sync completed for %d/%d endpoint(s)", synced, len(endpoints))
	s.recordSyncRunStatus(schedulerJobTubeShelf, nil)
}

func schedulerInterval(settings model.AppSettings) time.Duration {
	if settings.SyncIntervalMinutes <= 0 {
		return defaultSchedulerInterval
	}
	return time.Duration(settings.SyncIntervalMinutes) * time.Minute
}

func (s *Server) getSyncRunStatus(job string) syncRunStatus {
	s.schedulerMu.Lock()
	defer s.schedulerMu.Unlock()
	return s.schedulerStatus[job]
}

func (s *Server) recordSyncRunStatus(job string, err error) {
	s.schedulerMu.Lock()
	defer s.schedulerMu.Unlock()

	status := syncRunStatus{LastRunAt: time.Now().UTC(), LastStatus: "ok"}
	if err != nil {
		status.LastStatus = "error"
		status.LastError = err.Error()
	}
	if s.schedulerStatus == nil {
		s.schedulerStatus = make(map[string]syncRunStatus)
	}
	s.schedulerStatus[job] = status
}
