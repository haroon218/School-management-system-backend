package httpx

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

// TrustedProxyIP rewrites r.RemoteAddr to the real client IP when the API runs behind `hops` reverse
// proxies that append to X-Forwarded-For. It reads the hops-th entry from the RIGHT (the one our
// outermost proxy saw), so values a client puts in the header itself are ignored.
func TrustedProxyIP(hops int) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var ips []string
			for _, h := range r.Header.Values("X-Forwarded-For") {
				for _, p := range strings.Split(h, ",") {
					if p = strings.TrimSpace(p); p != "" {
						ips = append(ips, p)
					}
				}
			}
			if len(ips) >= hops {
				if ip, err := netip.ParseAddr(ips[len(ips)-hops]); err == nil {
					r.RemoteAddr = net.JoinHostPort(ip.String(), "0")
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// ClientIP returns the client IP from RemoteAddr (see TrustedProxyIP).
func ClientIP(r *http.Request) *netip.Addr {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return nil
	}
	return &ip
}

// RateLimit is a per-IP token-bucket limiter (in-memory; per API replica).
// Use on auth and public endpoints: r.With(httpx.RateLimit(10, time.Minute)).Post(...)
// Phase 2: move to Redis for a limit shared across replicas.
func RateLimit(requests int, per time.Duration) func(http.Handler) http.Handler {
	type entry struct {
		lim  *rate.Limiter
		seen time.Time
	}
	var (
		mu      sync.Mutex
		clients = map[string]*entry{}
		every   = rate.Every(per / time.Duration(requests))
	)
	go func() { // evict idle clients
		for range time.Tick(time.Minute) {
			mu.Lock()
			for k, e := range clients {
				if time.Since(e.seen) > 3*per {
					delete(clients, k)
				}
			}
			mu.Unlock()
		}
	}()
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := "unknown"
			if ip := ClientIP(r); ip != nil {
				key = ip.String()
			}
			mu.Lock()
			e, ok := clients[key]
			if !ok {
				e = &entry{lim: rate.NewLimiter(every, requests)}
				clients[key] = e
			}
			e.seen = time.Now()
			allowed := e.lim.Allow()
			mu.Unlock()
			if !allowed {
				w.Header().Set("Retry-After", "60")
				Error(w, r, apperr.RateLimited())
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
