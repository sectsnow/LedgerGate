package app

import (
	"slices"
	"time"

	"github.com/gin-gonic/gin"
)

// 拒绝发生在读取请求体之前，独立于用量、摘要和已结束请求缓存。
const rejectionLimit = 200

type gatewayRejection struct {
	At        time.Time `json:"at"`
	RequestID string    `json:"request_id"`
	KeyName   string    `json:"key_name"`
	ClientIP  string    `json:"client_ip"`
	Endpoint  string    `json:"endpoint"`
	Status    int       `json:"status"`
	Reason    string    `json:"reason"`
}

func (a *App) rejectGateway(c *gin.Context, key APIKey, status int, reason string) {
	row := gatewayRejection{
		At: time.Now(), RequestID: "deny_" + randomToken()[:20], KeyName: shortMetadata(key.Name),
		ClientIP: requestClientIP(c), Endpoint: c.FullPath(), Status: status, Reason: reason,
	}
	a.mu.Lock()
	if len(a.rejections) == rejectionLimit {
		copy(a.rejections, a.rejections[1:])
		a.rejections = a.rejections[:rejectionLimit-1]
	}
	a.rejections = append(a.rejections, row)
	a.mu.Unlock()
	c.Header("X-Request-ID", row.RequestID)
	fail(c, status, reason)
}

func (a *App) gatewayRejections(c *gin.Context) {
	a.mu.Lock()
	rows := append([]gatewayRejection{}, a.rejections...)
	a.mu.Unlock()
	slices.Reverse(rows)
	c.JSON(200, rows)
}
