package infraaction

import (
	"context"
	"encoding/json"
	"errors"
	"log"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	dom "pulsefeed/internal/domain/interaction"
)

// ActionReceipt is shared across API replicas and survives Redis failover.
// A missing result is ambiguous after a crash: never reissue that mutation.
type ActionReceipt struct {
	ID         int64  `gorm:"primaryKey;autoIncrement"`
	UserID     int64  `gorm:"not null;uniqueIndex:uk_action_request"`
	RequestKey string `gorm:"type:varbinary(128);not null;uniqueIndex:uk_action_request"`
	ClipID     int64
	Kind       string `gorm:"size:16"`
	Active     bool
	Committed  bool `gorm:"not null;default:false"`
	Result     []byte
	CreatedAt  int64 `gorm:"autoCreateTime;index:idx_request_time"`
}

func (ActionReceipt) TableName() string { return "pf_action_receipts" }

func (r *Repository) BeginAction(ctx context.Context, clipID int64, c *dom.ActionChange) (*dom.ActionResult, error) {
	db := r.db.WithContext(ctx)
	row := ActionReceipt{UserID: c.UserID, RequestKey: c.IdempotencyKey, ClipID: clipID, Kind: string(c.ActionType), Active: c.Active}
	err := db.Create(&row).Error
	if err == nil {
		c.ReceiptID = row.ID
		// Amortize cleanup over writes, retaining at least one day of receipts.
		if row.ID%64 == 0 {
			if e := db.Exec("DELETE FROM pf_action_receipts WHERE created_at < UNIX_TIMESTAMP()-86400 ORDER BY created_at LIMIT 256").Error; e != nil {
				log.Printf("action receipt cleanup: %v", e)
			}
		}
		return nil, nil
	}
	var dup *mysql.MySQLError
	if !errors.As(err, &dup) || dup.Number != 1062 {
		return nil, err
	}
	var prev ActionReceipt
	if err := db.Where("user_id=? AND request_key=?", c.UserID, c.IdempotencyKey).Take(&prev).Error; err != nil {
		return nil, err
	}
	if prev.ClipID != clipID || prev.Kind != string(c.ActionType) || prev.Active != c.Active {
		return nil, dom.ErrActionConflict
	}
	// Only the action transaction can prove that an interrupted request
	// was processed. Never infer that from elapsed time or current state.
	if len(prev.Result) == 0 {
		if !prev.Committed {
			return nil, dom.ErrActionConflict
		}
		recovered := &dom.ActionResult{ClipID: clipID, ActionType: c.ActionType}
		if err := fillUnchangedResult(db, clipID, c.UserID, recovered); err != nil {
			return nil, err
		}
		c.ReceiptID = prev.ID
		if err := r.FinishAction(ctx, *c, recovered); err != nil {
			return nil, err
		}
		// A concurrent API completion may have won the compare-and-set.
		if err := db.Take(&prev, prev.ID).Error; err != nil {
			return nil, err
		}
	}
	var result dom.ActionResult
	if err := json.Unmarshal(prev.Result, &result); err != nil {
		return nil, err
	}
	result.Changed = false
	return &result, nil
}

func (r *Repository) FinishAction(ctx context.Context, c dom.ActionChange, result *dom.ActionResult) error {
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}
	return r.db.WithContext(ctx).Model(&ActionReceipt{}).Where("id=? AND user_id=? AND request_key=? AND result IS NULL", c.ReceiptID, c.UserID, c.IdempotencyKey).UpdateColumn("result", data).Error
}

func markCommitted(tx *gorm.DB, clipID int64, changes []dom.ActionChange) error {
	var ids []int64
	for _, change := range changes {
		if change.ReceiptID > 0 {
			ids = append(ids, change.ReceiptID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	return tx.Model(&ActionReceipt{}).Where("id IN ? AND clip_id=? AND result IS NULL", ids, clipID).UpdateColumn("committed", true).Error
}
