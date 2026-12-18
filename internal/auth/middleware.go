package auth

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

const authenticatedUserIDKey = "auth.authenticated_user_id"

// RequireAuthentication validates the Bearer token and stores the
// authenticated user's ID in the Gin context.
func RequireAuthentication(tokenManager *TokenManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		if tokenManager == nil {
			abortUnauthorized(c)
			return
		}

		parts := strings.Fields(c.GetHeader("Authorization"))

		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			abortUnauthorized(c)
			return
		}

		claims, err := tokenManager.Validate(parts[1])
		if err != nil {
			abortUnauthorized(c)
			return
		}

		userID, err := strconv.ParseInt(claims.Subject, 10, 64)
		if err != nil || userID <= 0 {
			abortUnauthorized(c)
			return
		}

		c.Set(authenticatedUserIDKey, userID)

		c.Next()
	}
}

// AuthenticatedUserID returns the user ID established by
// RequireAuthentication.
//
// The boolean is false when the context does not contain a valid
// authenticated user ID.
func AuthenticatedUserID(c *gin.Context) (int64, bool) {
	if c == nil {
		return 0, false
	}

	value, exists := c.Get(authenticatedUserIDKey)
	if !exists {
		return 0, false
	}

	userID, ok := value.(int64)
	if !ok || userID <= 0 {
		return 0, false
	}

	return userID, true
}

func abortUnauthorized(c *gin.Context) {
	c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
		"error": "authentication required",
	})
}
