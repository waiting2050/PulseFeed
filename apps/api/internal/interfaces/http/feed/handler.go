// handler.go 实现 Feed 读取端点：参数解析、调用应用服务、领域错误映射。
package httpfeed

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"

	appfeed "pulsefeed/internal/application/feed"
	domfeed "pulsefeed/internal/domain/feed"
	"pulsefeed/internal/interfaces/http/middleware"

	"github.com/gin-gonic/gin"
)

// Handler 聚合 feed 相关端点。
type Handler struct {
	service *appfeed.Service
}

// New 创建 feed 处理器。
func New(service *appfeed.Service) *Handler {
	return &Handler{service: service}
}

// GetFeed 处理 GET /api/feed?scene=&cursor=&limit=，reader 可为未登录（可选 JWT）。
func (h *Handler) GetFeed(c *gin.Context) {
	limit := 0
	if raw := c.Query("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			fail(c, http.StatusBadRequest, "非法的 limit")
			return
		}
		limit = parsed
	}
	h.serve(c, &appfeed.FeedRequest{
		Scene:  c.Query("scene"),
		Cursor: c.Query("cursor"),
		Limit:  limit,
	})
}

// SearchFeed 处理 POST /api/feed-search，请求体与查询参数同义，供前端以 POST 方式翻页。
func (h *Handler) SearchFeed(c *gin.Context) {
	var req feedSearchRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "请求体非法")
		return
	}
	h.serve(c, &appfeed.FeedRequest{
		Scene:  req.Scene,
		Cursor: req.Cursor,
		Limit:  req.Limit,
	})
}

// serve 是两个端点的公共逻辑：附带读者身份与来源 IP 调用应用服务并输出分页响应。
func (h *Handler) serve(c *gin.Context, req *appfeed.FeedRequest) {
	viewerID, _ := middleware.UserIDFromContext(c)
	req.ViewerID = viewerID
	// ClientIP 已按 router.SetTrustedProxies 的配置解析，限流只信任可信代理透传的地址。
	req.ClientIP = c.ClientIP()

	result, err := h.service.GetFeed(c.Request.Context(), req)
	if err != nil {
		mapError(c, err)
		return
	}

	items := make([]feedEntryResponse, 0, len(result.Items))
	for _, entry := range result.Items {
		items = append(items, toFeedEntryResponse(entry))
	}
	ok(c, http.StatusOK, feedResponse{
		Items:      items,
		NextCursor: result.NextCursor,
		HasMore:    result.HasMore,
	})
}

// toFeedEntryResponse 将领域条目转换为传输层响应。
func toFeedEntryResponse(entry *domfeed.FeedEntry) feedEntryResponse {
	return feedEntryResponse{
		ClipID:    entry.ClipID,
		CreatorID: entry.CreatorID,
		Creator: feedCreatorResponse{
			UserID:    entry.Creator.UserID,
			Nickname:  entry.Creator.Nickname,
			AvatarURL: entry.Creator.AvatarURL,
			Following: entry.Creator.Following,
		},
		Title:        entry.Title,
		Description:  entry.Description,
		VideoURL:     entry.VideoURL,
		CoverURL:     entry.CoverURL,
		DurationMS:   entry.DurationMS,
		PublishedAt:  entry.PublishedAt,
		LikeCount:    entry.Stats.LikeCount,
		SaveCount:    entry.Stats.SaveCount,
		CommentCount: entry.Stats.CommentCount,
		PlayCount:    entry.Stats.PlayCount,
		Liked:        entry.Viewer.Liked,
		Saved:        entry.Viewer.Saved,
	}
}

// mapError 将 Feed 错误映射为 HTTP 状态码。
func mapError(c *gin.Context, err error) {
	var limited *domfeed.ErrFeedRateLimited
	if errors.As(err, &limited) {
		retryAfter := int(math.Ceil(limited.RetryAfter.Seconds()))
		if retryAfter < 1 {
			retryAfter = 1
		}
		c.Header("Retry-After", strconv.Itoa(retryAfter))
		fail(c, http.StatusTooManyRequests, err.Error())
		return
	}
	switch {
	case errors.Is(err, domfeed.ErrUnsupportedScene),
		errors.Is(err, domfeed.ErrInvalidCursor),
		errors.Is(err, domfeed.ErrInvalidCursorSignature),
		errors.Is(err, domfeed.ErrInvalidLimit):
		fail(c, http.StatusBadRequest, err.Error())
	case errors.Is(err, domfeed.ErrViewerRequired):
		fail(c, http.StatusUnauthorized, err.Error())
	case errors.Is(err, domfeed.ErrFeedDatabaseBusy):
		c.Header("Retry-After", "1")
		fail(c, http.StatusServiceUnavailable, "Feed 暂时繁忙，请稍后重试")
	default:
		fail(c, http.StatusInternalServerError, "内部错误")
	}
}

// ok 以统一信封返回成功响应。
func ok(c *gin.Context, status int, data any) {
	c.JSON(status, gin.H{"code": 0, "message": "ok", "data": data})
}

// fail 以统一信封返回错误响应，code 与 HTTP 状态码保持一致。
func fail(c *gin.Context, status int, message string) {
	c.JSON(status, gin.H{"code": status, "message": message})
}

func (h *Handler) GetCard(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("clipId"), 10, 64)
	if err != nil || id <= 0 {
		fail(c, 400, "无效的作品 ID")
		return
	}
	viewer, _ := middleware.UserIDFromContext(c)
	items, err := h.service.Cards(c.Request.Context(), viewer, []int64{id})
	if err != nil {
		mapError(c, err)
		return
	}
	if len(items) == 0 {
		fail(c, 404, "作品不存在或已下架")
		return
	}
	c.Header("Cache-Control", "private, no-store")
	ok(c, 200, toFeedEntryResponse(items[0]))
}

func (h *Handler) Collection(c *gin.Context) {
	viewer, authenticated := middleware.UserIDFromContext(c)
	if !authenticated || viewer <= 0 {
		fail(c, 401, "请先登录")
		return
	}
	kind, q := c.Query("kind"), strings.TrimSpace(c.Query("q"))
	switch kind {
	case "likes", "saves", "history":
	case "search":
		if q == "" || len([]rune(q)) > 128 {
			fail(c, 400, "请输入 1 至 128 个字符")
			return
		}
	default:
		fail(c, 400, "未知的作品分类")
		return
	}
	days := 0
	if raw := c.Query("days"); raw != "" {
		if kind != "search" || (raw != "7" && raw != "30") {
			fail(c, 400, "仅支持搜索最近 7 天或 30 天的作品")
			return
		}
		days, _ = strconv.Atoi(raw)
	}
	entries, next, err := h.service.Collection(c.Request.Context(), viewer, kind, q, c.Query("cursor"), days)
	if err != nil {
		mapError(c, err)
		return
	}
	items := make([]feedEntryResponse, 0, len(entries))
	for _, entry := range entries {
		items = append(items, toFeedEntryResponse(entry))
	}
	c.Header("Cache-Control", "private, no-store")
	ok(c, 200, feedResponse{Items: items, NextCursor: next, HasMore: next != ""})
}
