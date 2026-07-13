package server

import (
	"context"
	"time"
)

// The retention sweeper (mission-003, W-FOUND scaffolding for VAL-ORG-005A/B).
// store.PurgeExpired had ZERO production callers — a retention SETTING with
// nothing sweeping would make the org-settings UI a displayed lie, so the
// sweeper ships with the scaffolding. Each tick re-reads the org settings LIVE,
// so a changed retention moves both windows in the running server with no
// restart:
//
//   - usage_days    → store.PurgeExpired(now, retention) purges whole REPORT
//     rows past the window (the rows carry the usage; VAL-ORG-005A)
//   - messages_days → MessageDB.SetMaxAge moves the append-driven message
//     eviction window (VAL-ORG-005B)
//
// The two knobs are independent, proving the historic shared MaxAge const was
// genuinely split (D-002/FORK-6). audit is NEVER swept (the intentionally
// unbounded, tamper-evident store). W-ORG's PUT handler only persists settings;
// this loop (and the boot-time applyRetention call) picks them up.

// defaultRetentionSweepInterval is how often the sweeper re-reads settings and
// purges. Retention is measured in DAYS, so an hourly sweep is far inside the
// precision the setting promises.
const defaultRetentionSweepInterval = time.Hour

// messageRetentionSetter is the optional live-window seam a MessageStore may
// implement (MessageDB does). The interface stays unchanged so test fakes and
// future backends without a configurable window keep compiling.
type messageRetentionSetter interface {
	SetMaxAge(d time.Duration)
}

// applyRetention reads the org settings and applies both retention windows
// once: it moves the message window (when the backend supports it) and purges
// expired reports. It returns the number of report rows purged. Callable from
// the sweeper tick, from boot (main.go), and from W-ORG's settings mutation for
// immediate effect.
func (s *Server) applyRetention(ctx context.Context) int {
	settings, err := s.store.OrgSettings(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "retention: org settings read failed", "err", err)
		return 0
	}
	if setter, ok := s.messages.(messageRetentionSetter); ok {
		setter.SetMaxAge(time.Duration(settings.Retention.MessagesDays) * 24 * time.Hour)
	}
	retention := time.Duration(settings.Retention.UsageDays) * 24 * time.Hour
	purged, err := s.store.PurgeExpired(ctx, s.now(), retention)
	if err != nil {
		s.log.WarnContext(ctx, "retention: report purge failed", "err", err)
		return 0
	}
	if purged > 0 {
		s.log.InfoContext(ctx, "retention: purged expired reports",
			"purged", purged, "usage_days", settings.Retention.UsageDays)
	}
	return purged
}

// StartRetentionSweeper runs the retention loop on a ticker until ctx is
// cancelled or the SSE drain fires, applying retention once immediately so a
// restored snapshot is swept (and the message window set) at boot, not an hour
// later. The binary starts it; tests call applyRetention directly with a pinned
// clock.
func (s *Server) StartRetentionSweeper(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = defaultRetentionSweepInterval
	}
	s.applyRetention(ctx)
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.stopSSE:
				return
			case <-t.C:
				s.applyRetention(ctx)
			}
		}
	}()
}
