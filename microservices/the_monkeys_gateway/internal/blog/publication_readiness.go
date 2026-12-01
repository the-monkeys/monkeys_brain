package blog

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/the-monkeys/the_monkeys/microservices/the_monkeys_gateway/utils"
)

// Draft creation is asynchronous. Create alone does not grant Publish.
func publicationReadiness(ctx *gin.Context) {
	ctx.Header("Cache-Control", "no-store")
	if utils.CheckUserAccessInContext(ctx, "Publish") {
		ctx.JSON(http.StatusOK, gin.H{"ready": true})
		return
	}
	if utils.CheckUserAccessInContext(ctx, "Create") &&
		!utils.CheckUserAccessInContext(ctx, "Read") && !utils.CheckUserAccessInContext(ctx, "Edit") {
		ctx.JSON(http.StatusAccepted, gin.H{"ready": false})
		return
	}
	ctx.AbortWithStatusJSON(http.StatusForbidden, gin.H{"message": "you are not allowed to publish this post"})
}
