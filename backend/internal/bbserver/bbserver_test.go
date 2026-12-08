package bbserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/VITCS/super-couscous/backend/internal/scm"
)

func TestDiffToUnifiedHunks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"diffs":[
		 {"source":{"toString":"app.py"},"destination":{"toString":"app.py"},"hunks":[{"sourceLine":10,"sourceSpan":3,"destinationLine":10,"destinationSpan":4,
		   "segments":[{"type":"CONTEXT","lines":[{"line":"a"}]},{"type":"REMOVED","lines":[{"line":"old"}]},{"type":"ADDED","lines":[{"line":"new1"},{"line":"new2"}]},{"type":"CONTEXT","lines":[{"line":"z"}]}]}]},
		 {"source":{"toString":"gone.py"},"destination":null},
		 {"source":null,"destination":{"toString":"logo.png"},"binary":true}
		]}`))
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, Token: "t", Project: "ACME", Repo: "shop", HTTP: srv.Client()}
	files, err := c.Diff(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || files[0].Path != "app.py" || !files[1].Removed || files[1].Path != "gone.py" {
		t.Fatalf("files: %+v", files)
	}
	added := scm.AddedLines(files[0].Patch)
	if len(added) != 2 || !added[11] || !added[12] {
		t.Fatalf("added lines should be 11 and 12, got %v from\n%s", added, files[0].Patch)
	}
}

func TestSignature(t *testing.T) {
	body := []byte(`{"eventKey":"pr:opened"}`)
	if VerifySignature("s3cret", body, Sign("s3cret", body)) != nil {
		t.Fatal("valid signature rejected")
	}
	for _, bad := range []string{"", "sha256=00", Sign("other", body)} {
		if VerifySignature("s3cret", body, bad) == nil {
			t.Fatalf("bad signature %q accepted", bad)
		}
	}
}
