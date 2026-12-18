package handler

import "github.com/gin-gonic/gin"

// RegisterRoutes attaches all HTTP routes to the engine.
func RegisterRoutes(r *gin.Engine, links *LinkHandler, redirects *RedirectHandler) {
	r.GET("/health", Health)
	r.POST("/api/links", links.Create)
	r.GET("/:code", redirects.Redirect)
}
