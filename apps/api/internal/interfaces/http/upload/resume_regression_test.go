package httpupload

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResumeDifferentContent(t *testing.T) {
	repo := newFakeUploadRepo()
	h, dir := newMultipartTestHandler(t, repo, 4)
	engine := newMultipartTestEngine(t, h, 1)
	first := startMultipartSession(t, engine, "same.mp4", 8)
	id := first["upload_id"].(string)
	if r := doMultipartPart(t, engine, id, 1, []byte("AAAA"), false); r.Code != 200 {
		t.Fatal(r.Code)
	}
	resume := doMultipartJSON(t, engine, "POST", "/api/uploads/multipart", map[string]any{"filename": "same.mp4", "kind": "video", "size": 8})
	_, _, next := decodeMultipartEnvelope(t, resume)
	nextID := next["upload_id"].(string)
	t.Logf("reused=%t, already uploaded=%v", id == nextID, next["uploaded_parts"])
	uploaded, _ := next["uploaded_parts"].([]any)
	if len(uploaded) == 0 {
		if r := doMultipartPart(t, engine, nextID, 1, []byte("BBBB"), false); r.Code != 200 {
			t.Fatal(r.Code)
		}
	}
	if r := doMultipartPart(t, engine, nextID, 2, []byte("BBBB"), false); r.Code != 200 {
		t.Fatal(r.Code)
	}
	res := doMultipartJSON(t, engine, "POST", "/api/uploads/multipart/"+nextID+"/complete", map[string]string{})
	if res.Code != 201 {
		t.Fatal(res.Body.String())
	}
	_, _, result := decodeMultipartEnvelope(t, res)
	final, err := os.ReadFile(filepath.Join(dir, "video", filepath.Base(result["url"].(string))))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("status=%d, file=%q, expected=%q", res.Code, final, "BBBBBBBB")
	if string(final) != "BBBBBBBB" {
		t.Error("different file after resume")
	}
}
