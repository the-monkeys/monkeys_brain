package main

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	health "google.golang.org/grpc/health/grpc_health_v1"
)

// Reuse the application channels so a successful TCP dial alone never signals readiness.
func readiness(deps ...health.HealthClient) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		for _, dep := range deps {
			var resp *health.HealthCheckResponse
			var err error
			if dep != nil {
				resp, err = dep.Check(ctx, &health.HealthCheckRequest{})
			}
			if err != nil || resp.GetStatus() != health.HealthCheckResponse_SERVING {
				c.Header("Retry-After", "2")
				c.JSON(http.StatusServiceUnavailable, gin.H{"status": "starting"})
				return
			}
		}
		c.JSON(http.StatusOK, gin.H{"status": "healthy"})
	}
}
