// gorm.go 实现互动领域仓储端口：点赞/收藏以唯一索引做幂等判定并原子增减计数，
// 不锁定 pf_clips；评论写入/软删除同步维护 comment_count。
package infraaction

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	domclip "pulsefeed/internal/domain/clip"
	dominteraction "pulsefeed/internal/domain/interaction"
	infraaccount "pulsefeed/internal/infra/persistence/account"
	infraclip "pulsefeed/internal/infra/persistence/clip"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Repository 是互动仓储的 GORM 实现，db 由组合根装配时注入。
type Repository struct {
	db *gorm.DB
}

// 编译期断言：确保实现满足领域端口。
var _ dominteraction.Repository = (*Repository)(nil)

// New 创建互动仓储实现。
func New(db *gorm.DB) *Repository {
	return &Repository{db: db}
}

// writeAction serializes changes on the unique action row. Keep the watermark
// update separate: RowsAffected must reflect only a real status transition.
func writeAction(tx *gorm.DB, clipID int64, c dominteraction.ActionChange) (int64, error) {
	desired := dominteraction.StatusCanceled
	if c.Active {
		desired = dominteraction.StatusActive
	}
	out := tx.Exec(`INSERT INTO pf_actions (user_id, clip_id, action_type, status, idempotency_key, action_version, created_at, updated_at)
SELECT ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP(3), CURRENT_TIMESTAMP(3) FROM pf_clips WHERE id = ? AND status = ?
ON DUPLICATE KEY UPDATE
  idempotency_key = IF((action_version = 0 OR action_version < ?) AND pf_actions.status <> ? AND ? <> '', ?, pf_actions.idempotency_key),
  updated_at = IF((action_version = 0 OR action_version < ?) AND pf_actions.status <> ?, CURRENT_TIMESTAMP(3), pf_actions.updated_at),
  status = IF(action_version = 0 OR action_version < ?, ?, pf_actions.status)`,
		c.UserID, clipID, string(c.ActionType), desired, c.IdempotencyKey, c.Version, clipID, domclip.StatusPublished,
		c.Version, desired, c.IdempotencyKey, c.IdempotencyKey, c.Version, desired, c.Version, desired)
	if out.Error != nil {
		return 0, out.Error
	}
	if out.RowsAffected != 1 && c.Version > 0 {
		// The upsert holds the row lock until commit, including a same-state write.
		err := tx.Exec(`UPDATE pf_actions SET action_version = ?
 WHERE user_id = ? AND clip_id = ? AND action_type = ? AND action_version < ? AND status = ?`, c.Version, c.UserID, clipID, string(c.ActionType), c.Version, desired).Error
		if err != nil {
			return 0, err
		}
	}
	return out.RowsAffected, nil
}

// SetAction 把行为置为目标状态：由 uk_user_clip_type 唯一索引承担幂等，
// 一次条件插入的影响行数即可区分“首次写入 / 状态翻转 / 重复操作”，
// 不再先查后写，也不再对 pf_clips 加行锁；计数由数据库原子增减。
func (r *Repository) SetAction(ctx context.Context, clipID int64, change dominteraction.ActionChange) (*dominteraction.ActionResult, error) {
	actionType, active := change.ActionType, change.Active
	if !actionType.Valid() {
		return nil, dominteraction.ErrInvalidActionType
	}
	result := &dominteraction.ActionResult{ClipID: clipID, ActionType: actionType, Active: active}
	// READ COMMITTED 下条件插入对 pf_clips 只做一致性读、不取共享锁，
	// 避免为了“作品可互动”校验重新引入行锁。
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 1 = 新增行为，2 = 已有行为状态翻转，0 = 重复操作或作品不可互动。
		rows, err := writeAction(tx, clipID, change)
		if err != nil {
			return err
		}
		if err := markCommitted(tx, clipID, []dominteraction.ActionChange{change}); err != nil {
			return err
		}
		if change.RepairCache {
			if err := tx.Model(&ActionModel{}).Where("user_id=? AND clip_id=? AND action_type=?", change.UserID, clipID, change.ActionType).UpdateColumn("repair_cache", true).Error; err != nil {
				return err
			}
		}
		switch rows {
		case 1:
			// 首次行为：仅“启用”递增计数，首次取消保持计数稳定。
			result.Changed = active
			if active {
				if err := adjustStats(tx, clipID, actionType, 1); err != nil {
					return err
				}
			}
		case 2:
			// 已有行为状态翻转：按方向原子增减。
			delta := int64(-1)
			if active {
				delta = 1
			}
			if err := adjustStats(tx, clipID, actionType, delta); err != nil {
				return err
			}
			result.Changed = true
		default:
			// 影响 0 行：要么状态本就一致（幂等），要么作品不存在/非发布态。
			return fillUnchangedResult(tx, clipID, change.UserID, result)
		}

		like, save, err := readStats(tx, clipID)
		if err != nil {
			return err
		}
		result.LikeCount = like
		result.SaveCount = save
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// ApplyBatch 在同一事务内按顺序重放同一 clip 的多条行为变更：
// 每条变更的影响行数判定与 SetAction 完全一致，但计数只在批末按“当前值 + 顺序增量”写一次，
// 因此同一批事件只竞争一次 pf_clip_stats 行锁，而不是每条事件各抢一次。
func (r *Repository) ApplyBatch(ctx context.Context, clipID int64, changes []dominteraction.ActionChange) ([]dominteraction.BatchActionResult, error) {
	results := make([]dominteraction.BatchActionResult, len(changes))
	if len(changes) == 0 {
		return results, nil
	}

	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 按事件顺序分别汇总点赞和收藏，保留每一步计数归零的语义。
		deltas := make(map[dominteraction.ActionType]counterDelta, 2)
		hasUnchanged := false

		for i := range changes {
			if !changes[i].ActionType.Valid() {
				return dominteraction.ErrInvalidActionType
			}
			rows, err := writeAction(tx, clipID, changes[i])
			if err != nil {
				return err
			}
			switch rows {
			case 1:
				// 首次行为：仅“启用”递增计数，首次取消保持计数稳定。
				results[i].Changed = changes[i].Active
				if changes[i].Active {
					deltas[changes[i].ActionType] = deltas[changes[i].ActionType].add(1)
				}
			case 2:
				// 已有行为状态翻转：按方向累加，批末一次写入。
				delta := int64(-1)
				if changes[i].Active {
					delta = 1
				}
				results[i].Changed = true
				deltas[changes[i].ActionType] = deltas[changes[i].ActionType].add(delta)
			default:
				// 影响 0 行：要么状态本就一致（幂等），要么作品不存在/非发布态。
				hasUnchanged = true
			}
		}

		// 同一 clip 的批量事件共享一次存在性判定，避免为每条幂等命中重复查询。
		if hasUnchanged {
			if err := ensurePublishedClip(tx, clipID); err != nil {
				return err
			}
		}

		if err := markCommitted(tx, clipID, changes); err != nil {
			return err
		}
		if len(deltas) == 0 {
			return nil
		}
		likes, saves := deltas[dominteraction.ActionLike], deltas[dominteraction.ActionSave]
		// 单条 upsert 同时处理缺行和并发更新。MySQL 从左向右赋值，先判断时间戳。
		return tx.Exec(`INSERT INTO pf_clip_stats (clip_id, like_count, save_count, created_at, updated_at)
VALUES (?, ?, ?, CURRENT_TIMESTAMP(3), CURRENT_TIMESTAMP(3))
ON DUPLICATE KEY UPDATE
 updated_at = IF(like_count <> GREATEST(like_count + ?, ?) OR save_count <> GREATEST(save_count + ?, ?), CURRENT_TIMESTAMP(3), updated_at),
 like_count = GREATEST(like_count + ?, ?),
 save_count = GREATEST(save_count + ?, ?)`,
			clipID, likes.floor, saves.floor,
			likes.sum, likes.floor, saves.sum, saves.floor,
			likes.sum, likes.floor, saves.sum, saves.floor).Error
	}, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	return results, nil
}

// 批内逐次归零的结果是 max(初值 + sum, floor)，floor 为从零开始逐次执行的结果。
// 例如先取消再点赞，sum 为零，但最终值至少为 1。
type counterDelta struct{ sum, floor int64 }

func (d counterDelta) add(step int64) counterDelta {
	return counterDelta{sum: d.sum + step, floor: max(0, d.floor+step)}
}

// ensurePublishedClip 校验 clip 存在且为发布态，供批量落库在出现幂等命中时统一判定。
func ensurePublishedClip(tx *gorm.DB, clipID int64) error {
	var status int
	err := tx.Raw(`SELECT status FROM pf_clips WHERE id = ?`, clipID).Scan(&status).Error
	if err != nil {
		return err
	}
	if status != domclip.StatusPublished {
		return dominteraction.ErrClipNotFound
	}
	return nil
}

// ExistsPublished 判断 clip 是否存在且处于发布态，只做一次轻量只读查询。
func (r *Repository) ExistsPublished(ctx context.Context, clipID int64) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&infraclip.ClipModel{}).
		Where("id = ? AND status = ?", clipID, domclip.StatusPublished).
		Count(&count).Error
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// CreateComment 写入评论并递增 comment_count；同 (user_id, 幂等键) 命中时返回既有评论。
func (r *Repository) CreateComment(ctx context.Context, comment *dominteraction.Comment, idempotencyKey string) (*dominteraction.Comment, int64, error) {
	var saved *dominteraction.Comment
	var count int64

	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockPublishedClip(tx, comment.ClipID); err != nil {
			return err
		}
		stats, err := lockStats(tx, comment.ClipID)
		if err != nil {
			return err
		}

		// 幂等命中：直接返回既有评论，不再递增计数。
		if idempotencyKey != "" {
			var existing CommentModel
			findErr := tx.Where("user_id = ? AND idempotency_key = ?", comment.UserID, idempotencyKey).
				Take(&existing).Error
			if findErr == nil {
				if existing.ClipID != comment.ClipID || existing.ReplyToCommentID != comment.ReplyToCommentID || existing.Content != comment.Content {
					return dominteraction.ErrKeyConflict
				}
				saved = toComment(&existing)
				fillProfile(tx, saved)
				count = stats.CommentCount
				return nil
			}
			if !errors.Is(findErr, gorm.ErrRecordNotFound) {
				return findErr
			}
		}

		model := CommentModel{
			ClipID:         comment.ClipID,
			UserID:         comment.UserID,
			Content:        comment.Content,
			Status:         dominteraction.CommentStatusVisible,
			IdempotencyKey: idempotencyKeyPtr(idempotencyKey),
		}
		if comment.ReplyToCommentID > 0 {
			var target CommentModel
			err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("id = ? AND clip_id = ? AND status = ?", comment.ReplyToCommentID, comment.ClipID, dominteraction.CommentStatusVisible).
				Take(&target).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return dominteraction.ErrCommentNotFound
			}
			if err != nil {
				return err
			}
			model.ReplyToCommentID = target.ID
			model.RootCommentID = target.RootCommentID
			if model.RootCommentID == 0 {
				model.RootCommentID = target.ID
			}
		}
		if err := tx.Create(&model).Error; err != nil {
			if isDuplicateKeyError(err) {
				// 并发同键插入：回读既有评论，计数保持不变。
				var existing CommentModel
				if findErr := tx.Where("user_id = ? AND idempotency_key = ?", comment.UserID, idempotencyKey).
					Take(&existing).Error; findErr != nil {
					return findErr
				}
				if existing.ClipID != comment.ClipID || existing.ReplyToCommentID != comment.ReplyToCommentID || existing.Content != comment.Content {
					return dominteraction.ErrKeyConflict
				}
				saved = toComment(&existing)
				fillProfile(tx, saved)
				count = stats.CommentCount
				return nil
			}
			return err
		}

		stats.CommentCount++
		if err := tx.Model(&infraclip.ClipStatsModel{}).Where("clip_id = ?", stats.ClipID).
			UpdateColumn("comment_count", stats.CommentCount).Error; err != nil {
			return err
		}
		saved = toComment(&model)
		fillProfile(tx, saved)
		count = stats.CommentCount
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	return saved, count, nil
}

// DeleteComment 软删除评论；删除顶级评论时一并隐藏整个评论串。
func (r *Repository) DeleteComment(ctx context.Context, requesterID, commentID int64) (*dominteraction.DeletedComment, error) {
	result := &dominteraction.DeletedComment{CommentID: commentID}
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var location CommentModel
		err := tx.Select("clip_id").Where("id = ?", commentID).Take(&location).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return dominteraction.ErrCommentNotFound
		}
		if err != nil {
			return err
		}
		// 创建与删除都先锁作品，避免删评论串时插入新回复。
		var clip infraclip.ClipModel
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id", "creator_id").Where("id = ?", location.ClipID).Take(&clip).Error; err != nil &&
			!errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var model CommentModel
		err = tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", commentID).Take(&model).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return dominteraction.ErrCommentNotFound
		}
		if err != nil {
			return err
		}

		// 权限：评论作者本人或所属 clip 的创作者可删除。
		if model.UserID != requesterID && clip.CreatorID != requesterID {
			return dominteraction.ErrCommentPermissionDenied
		}

		stats, err := lockStats(tx, model.ClipID)
		if err != nil {
			return err
		}
		result.Status = model.Status
		result.CommentCount = stats.CommentCount
		if model.Status == dominteraction.CommentStatusDeleted {
			// 已是删除态：幂等返回，计数保持稳定。
			return nil
		}

		if err := tx.Model(&CommentModel{}).Where("id = ?", model.ID).
			Update("status", dominteraction.CommentStatusDeleted).Error; err != nil {
			return err
		}
		deletedCount := int64(1)
		if model.RootCommentID == 0 {
			deletedReplies := tx.Model(&CommentModel{}).
				Where("clip_id = ? AND root_comment_id = ? AND status = ?", model.ClipID, model.ID, dominteraction.CommentStatusVisible).
				Update("status", dominteraction.CommentStatusDeleted)
			if deletedReplies.Error != nil {
				return deletedReplies.Error
			}
			deletedCount += deletedReplies.RowsAffected
		}
		stats.CommentCount = max(0, stats.CommentCount-deletedCount)
		if err := tx.Model(&infraclip.ClipStatsModel{}).Where("clip_id = ?", stats.ClipID).
			UpdateColumn("comment_count", stats.CommentCount).Error; err != nil {
			return err
		}
		result.Status = dominteraction.CommentStatusDeleted
		result.CommentCount = stats.CommentCount
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// ListComments 按 (created_at, id) 递减分页，rootCommentID 为 0 时读取顶级评论。
func (r *Repository) ListComments(ctx context.Context, clipID, rootCommentID int64, cursor *dominteraction.CommentCursor, limit int) ([]*dominteraction.Comment, error) {
	query := r.db.WithContext(ctx).
		Table("pf_comments AS c").
		Select("c.id, c.clip_id, c.user_id, c.content, c.status, c.created_at, "+
			"c.root_comment_id, c.reply_to_comment_id, p.nickname AS nickname, p.avatar_url AS avatar_url, "+
			"COALESCE(target.user_id, 0) AS reply_to_user_id, COALESCE(recipient.nickname, '') AS reply_to_nickname").
		Joins("LEFT JOIN pf_user_profiles p ON p.user_id = c.user_id").
		Joins("LEFT JOIN pf_comments target ON target.id = c.reply_to_comment_id").
		Joins("LEFT JOIN pf_user_profiles recipient ON recipient.user_id = target.user_id").
		Where("c.clip_id = ? AND c.root_comment_id = ? AND c.status = ?", clipID, rootCommentID, dominteraction.CommentStatusVisible)
	if cursor != nil {
		query = query.Where(
			"c.created_at < ? OR (c.created_at = ? AND c.id < ?)",
			cursor.CreatedAt, cursor.CreatedAt, cursor.CommentID,
		)
	}

	var rows []commentRow
	if err := query.Order("c.created_at DESC, c.id DESC").Limit(limit).Scan(&rows).Error; err != nil {
		return nil, err
	}

	comments := make([]*dominteraction.Comment, 0, len(rows))
	for i := range rows {
		comments = append(comments, &dominteraction.Comment{
			ID:               rows[i].ID,
			ClipID:           rows[i].ClipID,
			UserID:           rows[i].UserID,
			Nickname:         rows[i].Nickname,
			AvatarURL:        rows[i].AvatarURL,
			Content:          rows[i].Content,
			Status:           rows[i].Status,
			CreatedAt:        rows[i].CreatedAt,
			RootCommentID:    rows[i].RootCommentID,
			ReplyToCommentID: rows[i].ReplyToCommentID,
			ReplyToUserID:    rows[i].ReplyToUserID,
			ReplyToNickname:  rows[i].ReplyToNickname,
		})
	}
	if rootCommentID == 0 && len(comments) > 0 {
		if err := r.fillReplyCounts(ctx, clipID, comments); err != nil {
			return nil, err
		}
	}
	return comments, nil
}

func (r *Repository) fillReplyCounts(ctx context.Context, clipID int64, roots []*dominteraction.Comment) error {
	rootIDs := make([]int64, 0, len(roots))
	for _, root := range roots {
		rootIDs = append(rootIDs, root.ID)
	}
	var counts []struct {
		RootCommentID int64
		ReplyCount    int64
	}
	if err := r.db.WithContext(ctx).Model(&CommentModel{}).
		Select("root_comment_id, COUNT(*) AS reply_count").
		Where("clip_id = ? AND root_comment_id IN ? AND status = ?", clipID, rootIDs, dominteraction.CommentStatusVisible).
		Group("root_comment_id").Scan(&counts).Error; err != nil {
		return err
	}
	byRoot := make(map[int64]int64, len(counts))
	for _, count := range counts {
		byRoot[count.RootCommentID] = count.ReplyCount
	}
	for _, root := range roots {
		root.ReplyCount = byRoot[root.ID]
	}
	return nil
}

// commentRow 是评论列表联查结果的行映射。
type commentRow struct {
	ID               int64
	ClipID           int64
	UserID           int64
	Content          string
	Status           int
	CreatedAt        time.Time
	Nickname         string
	AvatarURL        string
	RootCommentID    int64
	ReplyToCommentID int64
	ReplyToUserID    int64
	ReplyToNickname  string
}

// lockPublishedClip 以 FOR UPDATE 锁定 clip 行并校验其存在且为发布态。
func lockPublishedClip(tx *gorm.DB, clipID int64) error {
	var clip infraclip.ClipModel
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Select("id", "status").Where("id = ?", clipID).Take(&clip).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return dominteraction.ErrClipNotFound
	}
	if err != nil {
		return err
	}
	if clip.Status != domclip.StatusPublished {
		return dominteraction.ErrClipNotFound
	}
	return nil
}

// lockStats 以 FOR UPDATE 锁定计数行；缺失时补建 0 值行（正常发布路径不会发生）。
func lockStats(tx *gorm.DB, clipID int64) (*infraclip.ClipStatsModel, error) {
	var stats infraclip.ClipStatsModel
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("clip_id = ?", clipID).Take(&stats).Error
	if err == nil {
		return &stats, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	stats = infraclip.ClipStatsModel{ClipID: clipID}
	if err := tx.Create(&stats).Error; err != nil {
		return nil, err
	}
	return &stats, nil
}

// adjustStats 用单条 upsert 原子增减计数，不再先锁行再读改写：
// 计数行缺失时按增量建行（负增量归零），存在时在数据库侧完成增减并保证下限 0。
func adjustStats(tx *gorm.DB, clipID int64, actionType dominteraction.ActionType, delta int64) error {
	column := "like_count"
	if actionType == dominteraction.ActionSave {
		column = "save_count"
	}
	stmt := fmt.Sprintf(
		`INSERT INTO pf_clip_stats (clip_id, %s, created_at, updated_at)
VALUES (?, GREATEST(?, 0), CURRENT_TIMESTAMP(3), CURRENT_TIMESTAMP(3))
ON DUPLICATE KEY UPDATE %s = GREATEST(%s + ?, 0), updated_at = CURRENT_TIMESTAMP(3)`,
		column, column, column,
	)
	return tx.Exec(stmt, clipID, delta, delta).Error
}

// fillUnchangedResult 处理条件插入影响 0 行的情况：
// 作品不存在或非发布态返回 ErrClipNotFound，否则是重复操作，直接回填当前计数。
func fillUnchangedResult(tx *gorm.DB, clipID, userID int64, result *dominteraction.ActionResult) error {
	var snapshot struct {
		ActionStatus int
		Status       int
		LikeCount    int64
		SaveCount    int64
	}
	err := tx.Raw(
		`SELECT c.status AS status, a.status AS action_status,
       COALESCE(s.like_count, 0) AS like_count,
       COALESCE(s.save_count, 0) AS save_count
FROM pf_clips c
LEFT JOIN pf_actions a ON a.clip_id=c.id AND a.user_id=? AND a.action_type=?
LEFT JOIN pf_clip_stats s ON s.clip_id = c.id
WHERE c.id = ?`, userID, string(result.ActionType), clipID,
	).Scan(&snapshot).Error
	if err != nil {
		return err
	}
	if snapshot.Status != domclip.StatusPublished {
		return dominteraction.ErrClipNotFound
	}
	result.Active = snapshot.ActionStatus == dominteraction.StatusActive
	result.LikeCount = snapshot.LikeCount
	result.SaveCount = snapshot.SaveCount
	return nil
}

// readStats 读取最新计数；计数行缺失时按 0 处理。
func readStats(tx *gorm.DB, clipID int64) (int64, int64, error) {
	var stats infraclip.ClipStatsModel
	err := tx.Select("like_count", "save_count").Where("clip_id = ?", clipID).Take(&stats).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	return stats.LikeCount, stats.SaveCount, nil
}

// fillProfile 为评论补充作者昵称与头像；资料缺失时保留空值，不影响评论写入。
func fillProfile(tx *gorm.DB, comment *dominteraction.Comment) {
	var profile infraaccount.UserProfileModel
	if err := tx.Where("user_id = ?", comment.UserID).Take(&profile).Error; err == nil {
		comment.Nickname = profile.Nickname
		comment.AvatarURL = profile.AvatarURL
	}
	if comment.ReplyToCommentID > 0 {
		var target commentRow
		if err := tx.Table("pf_comments AS target").
			Select("target.user_id AS reply_to_user_id, COALESCE(recipient.nickname, '') AS reply_to_nickname").
			Joins("LEFT JOIN pf_user_profiles recipient ON recipient.user_id = target.user_id").
			Where("target.id = ?", comment.ReplyToCommentID).Take(&target).Error; err == nil {
			comment.ReplyToUserID = target.ReplyToUserID
			comment.ReplyToNickname = target.ReplyToNickname
		}
	}
}

// toComment 将 GORM 模型转换为领域评论实体。
func toComment(m *CommentModel) *dominteraction.Comment {
	return &dominteraction.Comment{
		ID:               m.ID,
		ClipID:           m.ClipID,
		UserID:           m.UserID,
		Content:          m.Content,
		Status:           m.Status,
		CreatedAt:        m.CreatedAt,
		RootCommentID:    m.RootCommentID,
		ReplyToCommentID: m.ReplyToCommentID,
	}
}

// idempotencyKeyPtr 把空幂等键归一为 NULL，避免唯一索引把多条无键评论判为冲突。
func idempotencyKeyPtr(key string) *string {
	if key == "" {
		return nil
	}
	return &key
}

// isDuplicateKeyError 判断是否为 MySQL 1062 唯一键冲突。
func isDuplicateKeyError(err error) bool {
	var mysqlErr *mysql.MySQLError
	return errors.As(err, &mysqlErr) && mysqlErr.Number == 1062
}

// LoadAction restores both state and ordering after a cache miss.
func (r *Repository) LoadAction(ctx context.Context, user, clip int64, kind dominteraction.ActionType) (bool, int64, error) {
	var row ActionModel
	err := r.db.WithContext(ctx).Select("status", "action_version").Where("user_id = ? AND clip_id = ? AND action_type = ?", user, clip, string(kind)).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, 0, nil
	}
	return row.Status == dominteraction.StatusActive, row.Version, err
}
