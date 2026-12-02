package security

// STATUS: DIAMANT VGT SUPREME

import (
	"crypto/rand"
	"encoding/hex"
	"net"
	"net/http"
	"strings"
	"time"
)

func (m *ServerAuthManager) pruneAttemptBucketsLocked(now time.Time) {
	if len(m.failedByIP) < MaxFailedLoginBuckets {
		return
	}
	var oldestIP string
	var oldestTime time.Time
	cutoff := now.Add(-LoginRateLimitWindow)
	for ip, b := range m.failedByIP {
		if now.After(b.lockedUntil) && b.lastSeen.Before(cutoff) {
			delete(m.failedByIP, ip)
			continue
		}
		if oldestIP == "" || b.lastSeen.Before(oldestTime) {
			oldestIP = ip
			oldestTime = b.lastSeen
		}
	}
	if len(m.failedByIP) >= MaxFailedLoginBuckets && oldestIP != "" {
		delete(m.failedByIP, oldestIP)
	}
}

func (m *ServerAuthManager) pruneSessionsLocked(now time.Time) {
	for k, s := range m.sessions {
		if !now.Before(s.ExpiresAt) {
			delete(m.sessions, k)
		}
	}
	for len(m.sessions) >= MaxActiveSessions {
		var oldestKey [32]byte
		var oldestTime time.Time
		first := true
		for k, s := range m.sessions {
			if first || s.LastSeenAt.Before(oldestTime) {
				oldestKey = k
				oldestTime = s.LastSeenAt
				first = false
			}
		}
		if first {
			break
		}
		delete(m.sessions, oldestKey)
	}
}

func extractRequestToken(r *http.Request) (token string, fromCookie bool) {
	if cookie, err := r.Cookie(ServerSessionCookieName); err == nil {
		val := strings.TrimSpace(cookie.Value)
		if len(val) == 64 {
			return val, true
		}
	}
	authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(strings.ToLower(authHeader), "bearer ") {
		val := strings.TrimSpace(authHeader[7:])
		if len(val) == 64 {
			return val, false
		}
	}
	return "", false
}

func isMutatingMethod(method string) bool {
	switch strings.ToUpper(method) {
	case http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch:
		return true
	default:
		return false
	}
}

func normalizeRemoteIP(addr string) string {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return "unknown"
	}
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return host
	}
	return addr
}

func truncateUserAgent(ua string) string {
	ua = strings.TrimSpace(ua)
	if len(ua) > 256 {
		return ua[:256]
	}
	return ua
}

func generateRandomHex(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}
