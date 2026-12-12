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

// DefaultMaxRateLimitKeys caps distinct in-memory keys per limiter map to prevent OOM under spray attacks.
const DefaultMaxRateLimitKeys = 10000

// ClientIP extracts the client IP address safely via the shared netiputil resolver without trusting
// spoofable X-Forwarded-For headers unless r.RemoteAddr belongs to an explicitly configured trusted proxy.
func ClientIP(r *http.Request, trustedProxies []string) string {
	prefixes, err := netiputil.ParseTrustedProxies(trustedProxies)
	if err != nil {
		prefixes = nil
	}
	return netiputil.ClientIP(r, prefixes)
}

// AuthRateLimiter provides thread-safe, memory-bounded sliding-window rate limiting per IP
// and optionally per email for authentication endpoints (SEC-T401-02 & SEC-T401-03).
type AuthRateLimiter struct {
	mu              sync.Mutex
	maxPerIP        int
	maxPerEmail     int
	maxKeys         int
	window          time.Duration
	trustedPrefixes []netip.Prefix
	now             func() time.Time
	lastSweep       time.Time
	ipHits          map[string][]time.Time
	emailHits       map[string][]time.Time
}

// NewAuthRateLimiter constructs an AuthRateLimiter with bounded memory and TTL eviction.
// If maxPerEmail <= 0, only per-IP limiting is enforced (e.g., for /auth/refresh).
func NewAuthRateLimiter(maxPerIP, maxPerEmail int, window time.Duration, trustedProxies []string) *AuthRateLimiter {
	if maxPerIP <= 0 {
		maxPerIP = 60
	}
	if window <= 0 {
		window = time.Minute
	}
	prefixes, err := netiputil.ParseTrustedProxies(trustedProxies)
	if err != nil {
		prefixes = nil
	}
	return &AuthRateLimiter{
		maxPerIP:        maxPerIP,
		maxPerEmail:     maxPerEmail,
		maxKeys:         DefaultMaxRateLimitKeys,
		window:          window,
		trustedPrefixes: prefixes,
		now:             func() time.Time { return time.Now().UTC() },
		ipHits:          make(map[string][]time.Time),
		emailHits:       make(map[string][]time.Time),
	}
}

// WithClock overrides the clock function for deterministic testing.
func (l *AuthRateLimiter) WithClock(now func() time.Time) *AuthRateLimiter {
	if now != nil {
		l.now = now
	}
	return l
}

// WithMaxKeys overrides the maximum number of tracked keys per map (for deterministic testing).
func (l *AuthRateLimiter) WithMaxKeys(maxKeys int) *AuthRateLimiter {
	if maxKeys > 0 {
		l.maxKeys = maxKeys
	}
	return l
}

// Middleware enforces sliding-window per-IP and (if configured) per-email rate limiting,
// returning 429 RATE_LIMITED with a Retry-After header when exceeded.
func (l *AuthRateLimiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := netiputil.ClientIP(r, l.trustedPrefixes)
		var email string

		if l.maxPerEmail > 0 && r.Body != nil {
			raw, err := io.ReadAll(io.LimitReader(r.Body, 16*1024))
			if err == nil {
				r.Body = io.NopCloser(bytes.NewReader(raw))
				var peek struct {
					Email string `json:"email"`
				}
				if json.Unmarshal(raw, &peek) == nil {
					email = strings.ToLower(strings.TrimSpace(peek.Email))
				}
			}
		}

		allowed, retryAfter := l.allow(ip, email)
		if !allowed {
			secs := int(retryAfter.Seconds())
			if secs < 1 {
				secs = 1
			}
			w.Header().Set("Retry-After", strconv.Itoa(secs))
			writeError(w, r, http.StatusTooManyRequests, "RATE_LIMITED", "Too many authentication requests. Please retry later.")
			return
		}

		next.ServeHTTP(w, r)
	})
}

func (l *AuthRateLimiter) allow(ip, email string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	cutoff := now.Add(-l.window)

	// Periodic stale-entry sweep to bound memory over time.
	if l.lastSweep.IsZero() {
		l.lastSweep = now
	} else if now.Sub(l.lastSweep) >= l.window {
		l.sweepExpiredLocked(cutoff)
		l.lastSweep = now
	}

	ipList := pruneTimestamps(l.ipHits[ip], cutoff)
	if len(ipList) >= l.maxPerIP {
		l.ipHits[ip] = ipList
		return false, l.window - now.Sub(ipList[0])
	}

	var emailList []time.Time
	if l.maxPerEmail > 0 && email != "" {
		emailList = pruneTimestamps(l.emailHits[email], cutoff)
		if len(emailList) >= l.maxPerEmail {
			l.emailHits[email] = emailList
			return false, l.window - now.Sub(emailList[0])
		}
	}

	// Enforce strict upper bound on map cardinality before inserting new keys.
	if _, exists := l.ipHits[ip]; !exists && len(l.ipHits) >= l.maxKeys {
		l.evictForCapacityLocked(l.ipHits, cutoff)
	}
	l.ipHits[ip] = append(ipList, now)

	if l.maxPerEmail > 0 && email != "" {
		if _, exists := l.emailHits[email]; !exists && len(l.emailHits) >= l.maxKeys {
			l.evictForCapacityLocked(l.emailHits, cutoff)
		}
		l.emailHits[email] = append(emailList, now)
	}

	return true, 0
}

func (l *AuthRateLimiter) sweepExpiredLocked(cutoff time.Time) {
	sweepMap(l.ipHits, cutoff)
	sweepMap(l.emailHits, cutoff)
}

func (l *AuthRateLimiter) evictForCapacityLocked(m map[string][]time.Time, cutoff time.Time) {
	sweepMap(m, cutoff)
	if len(m) < l.maxKeys {
		return
	}
	// Active spray attack: all keys are within the current window. Evict a bounded batch
	// (10%, minimum 1) so cardinality stays <= maxKeys with amortized O(1) cost.
	toEvict := l.maxKeys / 10
	if toEvict < 1 {
		toEvict = 1
	}
	evicted := 0
	for k := range m {
		delete(m, k)
		evicted++
		if evicted >= toEvict {
			break
		}
	}
}

func sweepMap(m map[string][]time.Time, cutoff time.Time) {
	for k, list := range m {
		pruned := pruneTimestamps(list, cutoff)
		if len(pruned) == 0 {
			delete(m, k)
		} else {
			m[k] = pruned
		}
	}
}

func pruneTimestamps(list []time.Time, cutoff time.Time) []time.Time {
	if len(list) == 0 {
		return list
	}
	idx := 0
	for idx < len(list) && !list[idx].After(cutoff) {
		idx++
	}
	if idx == 0 {
		return list
	}
	return append([]time.Time(nil), list[idx:]...)
}
