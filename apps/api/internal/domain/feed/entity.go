// entity.go 定义 feed 领域的场景枚举、Feed 条目、翻页游标编解码与热度公式。
package domfeed

import (
	"encoding/base64"
	"encoding/json"
	"math"
	"time"
)

const (
	// MaxFeedLimit 是 Feed 单页条数上限。
	MaxFeedLimit = 50
	// DefaultFeedLimit 是未显式指定 limit 时的默认页大小。
	DefaultFeedLimit = 20
)

// Scene 是 Feed 场景标识；S7 支持 latest，S11 接入 following，S14 接入 for-you，S15 接入 hot。
type Scene string

const (
	// SceneLatest 按发布时间严格递减的全站最新 Feed。
	SceneLatest Scene = "latest"
	// SceneFollowing 仅含当前读者关注创作者的 Feed（inbox + 大 V outbox 合并，S11 接入）。
	SceneFollowing Scene = "following"
	// SceneForYou 按推荐分数排序的个性化 Feed（S14 接入，要求登录）。
	SceneForYou Scene = "for-you"
	// SceneHot 按热度分（互动权重 / 时间衰减）排序的热榜（S15 接入）。
	SceneHot Scene = "hot"
)

// ParseScene 解析场景字符串；不支持的场景返回 ErrUnsupportedScene。
func ParseScene(s string) (Scene, error) {
	switch Scene(s) {
	case SceneLatest:
		return SceneLatest, nil
	case SceneFollowing:
		return SceneFollowing, nil
	case SceneForYou:
		return SceneForYou, nil
	case SceneHot:
		return SceneHot, nil
	default:
		return "", ErrUnsupportedScene
	}
}

// 热度权重与 ScoreHot 公式、Redis 分钟桶增量共用同一组常量，避免两套权重漂移：
// 点赞 3、收藏 4、评论 5、播放 1；HotWeight 为未类型化常量，可直接参与整型与浮点运算。
const (
	HotWeightLike    = 3
	HotWeightSave    = 4
	HotWeightComment = 5
	HotWeightPlay    = 1
)

// EntryStats 是 Feed 条目的互动计数，随 clip 发布创建为 0 值行。
type EntryStats struct {
	LikeCount    int64
	SaveCount    int64
	CommentCount int64
	PlayCount    int64
}

// ViewerState 是当前读者对条目的互动状态，未登录读者恒为 false。
type ViewerState struct {
	LikeVersion int64 `json:"-"`
	SaveVersion int64 `json:"-"`
	Liked       bool
	Saved       bool
}

// CreatorSummary 是卡片上的作者摘要：昵称、头像与当前读者是否已关注该作者。
// Following 由组装阶段按读者实时补齐，未登录或读自己时恒为 false。
type CreatorSummary struct {
	UserID    int64
	Nickname  string
	AvatarURL string
	Following bool
}

// FeedEntry 是 Feed 流中的一条条目：clip 视图 + 互动计数 + 读者互动状态 + 作者摘要。
// DurationMS 为媒体时长（毫秒），0 表示未探测到，前端不展示时长角标。
type FeedEntry struct {
	ClipID      int64
	CreatorID   int64
	Title       string
	Description string
	VideoURL    string
	CoverURL    string
	DurationMS  int64
	PublishedAt time.Time
	Stats       EntryStats
	Viewer      ViewerState
	Creator     CreatorSummary
	// Score 是 hot 场景的排序分数（Redis 分钟桶累计或 DB 回源计算值）；
	// 其余场景恒为 0，不参与展示，仅供生成 hot 游标锚点。
	Score float64
}

// PreloadClip 是预加载队列中的一条媒体信息，只携带客户端预取所需的公开字段。
type PreloadClip struct {
	ClipID     int64
	MediaURL   string
	CoverURL   string
	DurationMS int64
}

// HotItem 是热度窗口（最近 60 个分钟桶合并）中的一条 clip 及其累计热度增量。
type HotItem struct {
	ClipID int64
	Score  float64
}

// InboxEntry 是关注流收件箱/发件箱中的轻量条目，仅携带排序与归属字段；
// 完整卡片与计数由组装阶段经卡片/计数缓存与批量回源补齐。
type InboxEntry struct {
	ClipID      int64
	CreatorID   int64
	PublishedAt time.Time
}

// FollowedCreator 是读者关注中的一名创作者及其粉丝数，供大 V outbox 判定。
type FollowedCreator struct {
	CreatorID     int64
	FollowerCount int64
}

// Cursor 是 Feed 翻页游标：
// latest/following 使用 (published_at, clip_id) 严格递减；
// for-you 额外携带排序分数 score 与候选池快照 snapshot_at（D6 修正），保证跨分钟翻页稳定；
// hot 使用 (score, clip_id) 严格递减，PublishedAt 不参与。
type Cursor struct {
	Collection  string    `json:"collection,omitempty"`
	PublishedAt time.Time `json:"p"`
	ClipID      int64     `json:"c"`
	// Score 是推荐/热榜场景的排序分数，与 ClipID 组成 (score, clip_id) 严格小于过滤键。
	Score     float64 `json:"s,omitempty"`
	RankSaved bool    `json:"rs,omitempty"`
	HotSource string  `json:"hs,omitempty"`
	// SnapshotAt 固定推荐及热榜的首屏时间。
	SnapshotAt *time.Time `json:"t,omitempty"`
	// Version 是游标结构版本；0 表示毫秒改造前的旧游标（following 的时间边界只到秒）。
	// 对外仍是不透明编码，客户端无需理解该字段。
	Version int `json:"v,omitempty"`
}

// CursorVersionMilli 是 inbox/outbox 分值改为毫秒后的游标版本。
// following 读路径据此识别旧客户端的秒级游标：无法与新毫秒边界可靠比较，
// 降级为首屏（cursor=nil）而不是报错，保证旧客户端不会拿到 500，代价是回到第一页。
const CursorVersionMilli = 2

// EncodeCursor 将游标编码为 URL 安全字符串；nil 游标编码为空串。
func EncodeCursor(c *Cursor) string {
	if c == nil {
		return ""
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

// DecodeCursor 解析游标字符串；空串返回 nil 表示首页，非法串返回 ErrInvalidCursor。
func DecodeCursor(s string) (*Cursor, error) {
	if s == "" {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, ErrInvalidCursor
	}
	cursor := &Cursor{}
	if err := json.Unmarshal(raw, cursor); err != nil {
		return nil, ErrInvalidCursor
	}
	return cursor, nil
}

// ScoreHot 计算 clip 热度分：互动计数按行为加权后，按发布时间的小时年龄做幂衰减。
// S15 hot 场景的 Redis 分钟桶增量与 DB 回源排序共用同一组权重（HotWeight* 常量）。
func ScoreHot(stats EntryStats, publishedAt, now time.Time) float64 {
	weight := float64(stats.LikeCount*HotWeightLike + stats.SaveCount*HotWeightSave +
		stats.CommentCount*HotWeightComment + stats.PlayCount*HotWeightPlay)
	ageHours := now.Sub(publishedAt).Hours()
	if ageHours < 0 {
		ageHours = 0
	}
	return weight / math.Pow(ageHours+2, 1.5)
}
