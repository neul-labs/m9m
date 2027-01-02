package auth

import (
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// Defaults for the sign-in limiter: a client may make 10 credential attempts
// (sign-in, first-user registration, invite acceptance) at once, then one
// every 6 seconds, i.e. 10 a minute sustained.
const (
	DefaultAttemptBurst    = 10
	DefaultAttemptInterval = 6 * time.Second
)

// attemptLimiter is a per-client token bucket for the public credential
// endpoints. It keys on the connection's remote address only; forwarded-for
// headers are ignored because any client can set them.
type attemptLimiter struct {
	burst    float64
	interval time.Duration
	now      func() time.Time

	mu      sync.Mutex
	buckets map[string]*attemptBucket
	lastGC  time.Time
}

type attemptBucket struct {
	tokens float64
	last   time.Time
}

func newAttemptLimiter(burst int, interval time.Duration) *attemptLimiter {
	if burst < 1 {
		burst = 1
	}
	return &attemptLimiter{
		burst:    float64(burst),
		interval: interval,
		now:      time.Now,
		buckets:  make(map[string]*attemptBucket),
	}
}

// allow takes one attempt for key. When none is left it returns false and how
// long until the next one.
func (l *attemptLimiter) allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	l.gc(now)

	b, ok := l.buckets[key]
	if !ok {
		b = &attemptBucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	}
	if l.interval > 0 {
		b.tokens += float64(now.Sub(b.last)) / float64(l.interval)
		if b.tokens > l.burst {
			b.tokens = l.burst
		}
	}
	b.last = now

	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	wait := time.Duration((1 - b.tokens) * float64(l.interval))
	return false, wait
}

// gc drops buckets that have refilled completely, at most once a minute, so
// the map can't grow without bound.
func (l *attemptLimiter) gc(now time.Time) {
	if now.Sub(l.lastGC) < time.Minute {
		return
	}
	l.lastGC = now
	full := time.Duration(l.burst * float64(l.interval))
	for k, b := range l.buckets {
		if now.Sub(b.last) >= full {
			delete(l.buckets, k)
		}
	}
}

// limit wraps a public credential handler. OPTIONS (CORS preflight) is not
// counted.
func (l *attemptLimiter) limit(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if l == nil || r.Method == http.MethodOptions {
			next(w, r)
			return
		}
		ok, wait := l.allow(remoteHost(r))
		if !ok {
			secs := int((wait + time.Second - 1) / time.Second)
			if secs < 1 {
				secs = 1
			}
			w.Header().Set("Retry-After", strconv.Itoa(secs))
			writeError(w, http.StatusTooManyRequests, "Too many attempts. Try again later.")
			return
		}
		next(w, r)
	}
}

// remoteHost is the IP of the direct peer, without the port.
func remoteHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
