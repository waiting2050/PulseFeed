package infraaction

import (
	"context"
	dom "pulsefeed/internal/domain/interaction"
)

// DrainRepairs 只清除读到的版本，期间若有新写入则留到下一轮。
func (r *Repository) DrainRepairs(ctx context.Context, repair func(context.Context, int64, dom.ActionChange) error) error {
	var rows []ActionModel
	db := r.db.WithContext(ctx)
	if err := db.Where("repair_cache = ?", true).Order("id").Limit(100).Find(&rows).Error; err != nil {
		return err
	}
	for _, a := range rows {
		ch := dom.ActionChange{UserID: a.UserID, ActionType: dom.ActionType(a.ActionType), Version: a.Version, Active: a.Status == dom.StatusActive}
		if err := repair(ctx, a.ClipID, ch); err != nil {
			return err
		}
		if err := db.Model(&ActionModel{}).Where("id=? AND action_version=?", a.ID, a.Version).UpdateColumn("repair_cache", false).Error; err != nil {
			return err
		}
	}
	return nil
}
