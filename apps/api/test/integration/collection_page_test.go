//go:build integration

package integration

import (
	"context"
	"fmt"
	clip "pulsefeed/internal/infra/persistence/clip"
	feed "pulsefeed/internal/infra/persistence/feed"
	impression "pulsefeed/internal/infra/persistence/impression"
	action "pulsefeed/internal/infra/persistence/interaction"
	"testing"
	"time"
)

func TestCollectionBoundary(t *testing.T) {
	const viewer int64 = 93881
	stamp := time.Now().Truncate(time.Second)
	prefix := "collection-page" // seedClip appends the schema to the key.
	repo := feed.New(testDB)
	var ids []int64
	defer func() {
		testDB.Delete(&action.ActionModel{}, "user_id=?", viewer)
		testDB.Delete(&impression.PlayEventModel{}, "viewer_id=?", viewer)
		testDB.Delete(&clip.ClipModel{}, "id IN ?", ids)
	}()
	for i := 0; i < 51; i++ {
		title := fmt.Sprintf("%s-%d", prefix, i)
		id := seedClip(t, viewer, title, stamp, 1)
		ids = append(ids, id)
		future := stamp.Add(time.Hour)
		filtered, _, err := repo.CollectionIDs(context.Background(), viewer, "search", prefix, &future, nil)
		if err != nil || len(filtered) != 0 {
			t.Fatal(filtered, err)
		}
		for _, kind := range []string{"LIKE", "SAVE"} {
			if err := testDB.Create(&action.ActionModel{ClipID: id, UserID: viewer, ActionType: kind, Status: 1, UpdatedAt: stamp}).Error; err != nil {
				t.Fatal(err)
			}
		}
		if err := testDB.Create(&impression.PlayEventModel{ClipID: id, ViewerID: viewer, EventType: "play", EventID: title, CreatedAt: stamp}).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, kind := range []string{"search", "likes", "saves", "history"} {
		first, cur, err := repo.CollectionIDs(context.Background(), viewer, kind, prefix, nil, nil)
		if err != nil || len(first) != 50 || cur == nil {
			t.Fatal(kind, len(first), cur, err)
		}
		last, end, err := repo.CollectionIDs(context.Background(), viewer, kind, prefix, nil, cur)
		if err != nil || len(last) != 1 || end != nil {
			t.Fatal(kind, len(last), end, err)
		}
		for i, id := range append(first, last...) {
			if id != ids[50-i] {
				t.Fatal(kind, i, id)
			}
		}
	}
}
