//go:build integration

package integration

import (
	"context"
	"errors"
	"testing"
	"time"

	appinteraction "pulsefeed/internal/application/interaction"
	dominteraction "pulsefeed/internal/domain/interaction"
	infraclip "pulsefeed/internal/infra/persistence/clip"
	infraaction "pulsefeed/internal/infra/persistence/interaction"
)

func TestCommentThread(t *testing.T) {
	ctx := context.Background()
	const creatorID int64 = 9901
	clipID := seedClip(t, creatorID, "comment-thread", time.Now(), 1)
	otherClipID := seedClip(t, creatorID, "comment-other-clip", time.Now(), 1)
	t.Cleanup(func() {
		clipIDs := []int64{clipID, otherClipID}
		testDB.Delete(&infraaction.CommentModel{}, "clip_id IN ?", clipIDs)
		testDB.Delete(&infraclip.ClipStatsModel{}, "clip_id IN ?", clipIDs)
		testDB.Delete(&infraclip.ClipModel{}, "id IN ?", clipIDs)
	})
	service := appinteraction.New(infraaction.New(testDB))
	post := func(userID, targetID int64, key string) (*dominteraction.Comment, int64) {
		t.Helper()
		comment, count, err := service.CreateCommentWithReply(ctx, userID, clipID, "comment", key, targetID)
		if err != nil {
			t.Fatal(err)
		}
		return comment, count
	}

	root, _ := post(9902, 0, "")
	first, _ := post(9903, root.ID, "")
	key := uniqueKey("comment-nested-reply")
	second, count := post(9904, first.ID, key)
	if first.RootCommentID != root.ID || second.RootCommentID != root.ID ||
		second.ReplyToCommentID != first.ID || second.ReplyToUserID != first.UserID || count != 3 {
		t.Fatalf("reply lineage or count incorrect: first=%+v second=%+v count=%d", first, second, count)
	}
	if _, _, err := service.CreateCommentWithReply(ctx, 9904, otherClipID, "wrong clip", key, 0); !errors.Is(err, dominteraction.ErrKeyConflict) {
		t.Fatalf("cross-clip key must conflict: %v", err)
	}
	replayed, count := post(9904, first.ID, key)
	if replayed.ID != second.ID || count != 3 {
		t.Fatalf("reply retry changed ID or count: reply=%+v count=%d", replayed, count)
	}
	if _, _, err := service.CreateCommentWithReply(ctx, 9904, otherClipID, "wrong clip", "", first.ID); !errors.Is(err, dominteraction.ErrCommentNotFound) {
		t.Fatalf("expected comment not found for a reply on another clip, got %v", err)
	}

	roots, err := service.ListComments(ctx, clipID, "", 20)
	if err != nil || len(roots.Items) != 1 || roots.Items[0].ID != root.ID || roots.Items[0].ReplyCount != 2 {
		t.Fatalf("expected only the root with 2 replies: page=%+v err=%v", roots, err)
	}
	page, err := service.ListCommentPage(ctx, clipID, root.ID, "", 1)
	if err != nil || !page.HasMore || len(page.Items) != 1 || page.Items[0].ID != second.ID ||
		page.Items[0].ReplyToUserID != first.UserID {
		t.Fatalf("unexpected first reply page: page=%+v err=%v", page, err)
	}
	next, err := service.ListCommentPage(ctx, clipID, root.ID, page.NextCursor, 1)
	if err != nil || next.HasMore || len(next.Items) != 1 || next.Items[0].ID != first.ID {
		t.Fatalf("unexpected second reply page: page=%+v err=%v", next, err)
	}

	deleted, err := service.DeleteComment(ctx, first.UserID, first.ID)
	if err != nil || deleted.CommentCount != 2 {
		t.Fatalf("deleting a reply should keep its sibling reply: result=%+v err=%v", deleted, err)
	}
	deleted, err = service.DeleteComment(ctx, creatorID, root.ID)
	if err != nil || deleted.CommentCount != 0 {
		t.Fatalf("deleting the root should hide its remaining reply: result=%+v err=%v", deleted, err)
	}
	empty, err := service.ListCommentPage(ctx, clipID, root.ID, "", 20)
	if err != nil || len(empty.Items) != 0 {
		t.Fatalf("deleted thread is still visible: page=%+v err=%v", empty, err)
	}
	if _, _, err := service.CreateCommentWithReply(ctx, 9904, clipID, "deleted thread", "", second.ID); !errors.Is(err, dominteraction.ErrCommentNotFound) {
		t.Fatalf("expected comment not found for a deleted thread, got %v", err)
	}
}
