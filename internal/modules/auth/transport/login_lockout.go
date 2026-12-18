package transport

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tevvit/tevvit-backend/internal/platform/netiputil"
)

// LoginLockout blocks password guessing. It counts failed logins (HTTP 401 from the wrapped
// handler) per email and per client IP inside a sliding window. Once a limit is reached, further
// attempts for that email or from that IP are refused with 429 for LockDuration without the
// password being checked. A successful login clears the email's failures.
//
// State is in memory: Tevvit runs a single API instance, and a restart only shortens a lockout.
type LoginLockout struct {
	mu              sync.Mutex
	maxPerEmail     int
	maxPerIP        int
	window          time.Duration
	lockDuration    time.Duration
	maxKeys         int
	trustedPrefixes []netip.Prefix
	now             func() time.Time
	failures        map[string][]time.Time
	lockedUntil     map[string]time.Time
}

// LoginLockoutConfig sets the lockout limits. Zero values use the defaults shown.
type LoginLockoutConfig struct {
	MaxFailuresPerEmail int           // default 5
	MaxFailuresPerIP    int           // default 20
	Window              time.Duration // default 15m
	LockDuration        time.Duration // default 15m
	TrustedProxies      []string
}

// NewLoginLockout builds a LoginLockout.
func NewLoginLockout(cfg LoginLockoutConfig) *LoginLockout {
	if cfg.MaxFailuresPerEmail <= 0 {
		cfg.MaxFailuresPerEmail = 5
	}
	if cfg.MaxFailuresPerIP <= 0 {
		cfg.MaxFailuresPerIP = 20
	}
	if cfg.Window <= 0 {
		cfg.Window = 15 * time.Minute
	}
	if cfg.LockDuration <= 0 {
		cfg.LockDuration = 15 * time.Minute
	}
	prefixes, err := netiputil.ParseTrustedProxies(cfg.TrustedProxies)
	if err != nil {
		prefixes = nil
	}
	return &LoginLockout{
		maxPerEmail:     cfg.MaxFailuresPerEmail,
		maxPerIP:        cfg.MaxFailuresPerIP,
		window:          cfg.Window,
		lockDuration:    cfg.LockDuration,
		maxKeys:         DefaultMaxRateLimitKeys,
		trustedPrefixes: prefixes,
		now:             func() time.Time { return time.Now().UTC() },
		failures:        make(map[string][]time.Time),
		lockedUntil:     make(map[string]time.Time),
	}
}

// WithClock overrides the clock (tests).
func (l *LoginLockout) WithClock(now func() time.Time) *LoginLockout {
	if now != nil {
		l.now = now
	}
	return l
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

// Middleware wraps a login handler.
func (l *LoginLockout) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ipKey := "ip:" + netiputil.ClientIP(r, l.trustedPrefixes)
		emailKey := ""
		if r.Body != nil {
			raw, err := io.ReadAll(io.LimitReader(r.Body, 16*1024))
			if err == nil {
				r.Body = io.NopCloser(bytes.NewReader(raw))
				var peek struct {
					Email string `json:"email"`
				}
				if json.Unmarshal(raw, &peek) == nil {
					if e := strings.ToLower(strings.TrimSpace(peek.Email)); e != "" {
						emailKey = "email:" + e
					}
				}
			}
		}

		if wait := l.lockedFor(ipKey, emailKey); wait > 0 {
			secs := int(wait.Seconds())
			if secs < 1 {
				secs = 1
			}
			w.Header().Set("Retry-After", strconv.Itoa(secs))
			writeError(w, r, http.StatusTooManyRequests, "LOGIN_LOCKED",
				"Too many failed sign-in attempts. Please wait and try again, or reset your password.")
			return
		}

		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)

		switch {
		case rec.status == http.StatusUnauthorized:
			l.recordFailure(ipKey, l.maxPerIP)
			if emailKey != "" {
				l.recordFailure(emailKey, l.maxPerEmail)
			}
		case rec.status >= 200 && rec.status < 300 && emailKey != "":
			l.clear(emailKey)
		}
	})
}

func (l *LoginLockout) lockedFor(keys ...string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	var longest time.Duration
	for _, k := range keys {
		if k == "" {
			continue
		}
		until, ok := l.lockedUntil[k]
		if !ok {
			continue
		}
		if !now.Before(until) {
			delete(l.lockedUntil, k)
			continue
		}
		if d := until.Sub(now); d > longest {
			longest = d
		}
	}
	return longest
}

func (l *LoginLockout) recordFailure(key string, limit int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	cutoff := now.Add(-l.window)
	if len(l.failures) >= l.maxKeys {
		l.sweepLocked(cutoff, now)
	}
	hits := l.failures[key][:0]
	for _, t := range l.failures[key] {
		if t.After(cutoff) {
			hits = append(hits, t)
		}
	}
	hits = append(hits, now)
	if len(hits) >= limit {
		l.lockedUntil[key] = now.Add(l.lockDuration)
		delete(l.failures, key)
		return
	}
	l.failures[key] = hits
}

func (l *LoginLockout) clear(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.failures, key)
}

func (l *LoginLockout) sweepLocked(cutoff, now time.Time) {
	for k, hits := range l.failures {
		if len(hits) == 0 || !hits[len(hits)-1].After(cutoff) {
			delete(l.failures, k)
		}
	}
	for k, until := range l.lockedUntil {
		if !now.Before(until) {
			delete(l.lockedUntil, k)
		}
	}
}
