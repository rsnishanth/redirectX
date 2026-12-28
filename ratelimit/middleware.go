package ratelimit

import (
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
)

var limitedBody = []byte(`{"error":"rate limit exceeded"}`)

// Middleware limits requests per client IP using an in-memory Limiter.
func Middleware(l *Limiter) gin.HandlerFunc {
	return MiddlewareWithStore(l, nil)
}

// MiddlewareWithStore limits requests per client IP using s, records outcomes in m
// when non-nil, and sets X-RateLimit-* headers on every response.
func MiddlewareWithStore(s Store, m *Metrics) gin.HandlerFunc {
	return func(c *gin.Context) {
		res := s.Check(c.Request.Context(), c.ClientIP())
		c.Header("X-RateLimit-Limit", strconv.Itoa(res.Limit))
		c.Header("X-RateLimit-Remaining", strconv.Itoa(res.Remaining))
		c.Header("X-RateLimit-Reset", strconv.FormatInt(res.ResetAt.Unix(), 10))

		if res.Allowed {
			if m != nil {
				m.IncAllowed()
			}
			c.Next()
			return
		}
		if m != nil {
			m.IncDenied()
		}
		c.Header("Retry-After", strconv.Itoa(retryAfterSeconds(res.RetryAfter)))
		c.Data(http.StatusTooManyRequests, gin.MIMEJSON, limitedBody)
		c.Abort()
	}
}

// retryAfterSeconds rounds d up to whole seconds, with a minimum of 1.
func retryAfterSeconds(d time.Duration) int {
	s := int(math.Ceil(d.Seconds()))
	if s < 1 {
		return 1
	}
	return s
}
